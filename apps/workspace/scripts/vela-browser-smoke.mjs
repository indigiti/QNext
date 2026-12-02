// Deterministic smoke of the built browser bundle, not a broker/live certification.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
const require = createRequire(join(process.env.PLAYWRIGHT_ROOT, 'package.json'));
const { chromium } = require('playwright');
const base = process.env.QNEXT_SMOKE_URL ?? 'http://127.0.0.1:4173/qnext/';
const evidence = process.env.QNEXT_SMOKE_EVIDENCE ?? 'smoke-evidence';
await mkdir(evidence, { recursive: true });
const symbols = ['NIFTY', 'NIFTY-SYN', 'NIFTY-SYN+'].map((ticker, i) => ({
  instrument_id: i === 0 ? 'NSE:NIFTY50' : 'QNEXT:' + ticker,
  ticker, description: ticker, type: 'index', prefix: i === 0 ? 'NSE' : 'QNEXT',
  currency: 'INR', timezone: 'Asia/Kolkata', calendar_id: 'NSE_EQ', synthetic: i > 0,
}));
const day = 86400000;
const steps = { '5s': 5000, '1m': 60000 };
const normalize = value => String(value).toLowerCase() === '1' ? '1m' : String(value).toLowerCase();
const makeBar = (time, close) => ({
  time, open: close - 1, high: close + 2, low: close - 3, close, volume: 42,
  revision: 1, final: true, quality: 'GOOD',
});
const browser = await chromium.launch({ headless: true });
try {
  for (const symbol of symbols) {
    for (const timeframe of Object.keys(steps)) {
      const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const page = await context.newPage();
      const errors = [];
      const delivered = [];
      const history = [];
      const subscriptions = [];
      const step = steps[timeframe];
      const anchor = Math.floor(Date.now() / step) * step;
      const label = symbol.ticker.replace('+', 'PLUS') + '-' + timeframe;
      page.on('pageerror', error => errors.push(error.message));
      try {
        await page.addInitScript(({ id, timeframe }) => {
          window.__QNEXT_CONFIG__ = { chartEngine: 'vela', symbol: id, timeframe };
        }, { id: symbol.instrument_id, timeframe });
        await page.route('**/api/v1/**', async route => {
          const url = new URL(route.request().url());
          const endpoint = url.pathname.split('/').filter(Boolean).at(-1);
          let payload = {};
          switch (endpoint) {
            case 'symbols': payload = { symbols }; break;
            case 'timeframes': payload = { timeframes: ['5s','15s','30s','1m','2m','3m','5m','15m','1h','1D'] }; break;
            case 'workspace-settings': payload = { chartEngine: 'vela', lightweightLayout: 1, lightweightSync: true }; break;
            case 'indicators': payload = { indicators: [] }; break;
            case 'calendar': payload = { windows: [[anchor - 30 * day, anchor + day]] }; break;
            case 'bars': {
              const tf = normalize(url.searchParams.get('timeframe'));
              const span = steps[tf] ?? 60000;
              const end = Math.min(anchor - span, Number(url.searchParams.get('to_ms') ?? anchor));
              const start = Number(url.searchParams.get('from_ms') ?? end - 120 * span);
              const bars = Array.from({ length: 120 }, (_, i) => makeBar(end - (119 - i) * span, i === 119 ? 25123.45 : 25000 + i))
                .filter(b => b.time >= start && b.time <= end);
              if (bars.length) history.push({ id: url.searchParams.get('instrument_id'), tf });
              payload = { bars };
              break;
            }
            case 'paper-markers': payload = { available: false, enabled: false, markers: [] }; break;
            case 'calicells': payload = { readings: [] }; break;
          }
          await route.fulfill({ json: payload });
        });
        await page.routeWebSocket('**/api/v1/stream*', ws => {
          ws.onMessage(raw => {
            const msg = JSON.parse(String(raw));
            if (msg.op !== 'subscribe') return;
            const streamID = 'fixture-' + subscriptions.length;
            subscriptions.push({ id: msg.symbol, tf: normalize(msg.timeframe), ws, streamID });
            ws.send(JSON.stringify({ op: 'subscribed', symbol: msg.symbol, timeframe: msg.timeframe, stream_id: streamID, seq: 0 }));
          });
        });
        await page.goto(base, { waitUntil: 'domcontentloaded' });
        await page.waitForFunction(() => {
          const chart = window.__QNEXT_WORKSPACE__?.chart;
          if (!chart || window.__QNEXT_LIGHTWEIGHT_WORKSPACE__) return false;
          const range = chart.getVisibleRange();
          return !!range && Number.isFinite(range.from) && Number.isFinite(range.to) && range.to > range.from &&
            [...document.querySelectorAll('#app canvas')].some(c => c.getBoundingClientRect().width > 100 && c.getBoundingClientRect().height > 100);
        }, undefined, { timeout: 30000 });
        assert(history.some(h => h.id === symbol.instrument_id && h.tf === timeframe), label + ': expected nonempty history response');
        await page.waitForFunction(() => document.title.includes('25,123.45'), undefined, { timeout: 15000 });
        const deadline = Date.now() + 15000;
        let subscription;
        while (!(subscription = subscriptions.find(s => s.id === symbol.instrument_id && s.tf === timeframe))) {
          if (Date.now() > deadline) throw new Error(label + ': no expected WebSocket subscription');
          await new Promise(resolve => setTimeout(resolve, 100));
        }
        subscription.ws.send(JSON.stringify({ op: 'update', stream_id: subscription.streamID, seq: 1,
          bar: makeBar(anchor, 25124.56) }));
        await page.waitForFunction(() => document.title.includes('25,124.56'), undefined, { timeout: 15000 });
        delivered.push(label);
        assert.deepEqual(errors, [], label + ': uncaught browser errors');
        await page.screenshot({ path: join(evidence, label + '.png') });
        console.log('VELA_BROWSER_PASS', label);
      } catch (error) {
        await page.screenshot({ path: join(evidence, label + '-FAIL.png') }).catch(() => {});
        console.error('VELA_BROWSER_FAIL', label, { errors, history, subscriptions: subscriptions.map(({id,tf}) => ({id,tf})), delivered });
        throw error;
      } finally {
        await context.close();
      }
    }
  }
} finally {
  await browser.close();
}
