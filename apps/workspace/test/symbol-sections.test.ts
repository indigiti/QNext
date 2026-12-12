/// <reference types="vite/client" />
import { describe, expect, it } from 'vitest';
import {
  CORE_INDEX_SYMBOLS, CORE_GROUP_ID, NSE_MINUTE_GROUP_ID, orderVisibleSymbols,
  symbolSection,
} from '../src/symbol-sections';
import lightweight from '../src/charts/lightweight-workspace.ts?raw';
import admin from '../../ops-console/src/main.ts?raw';
import shell from '../../ops-console/src/admin-shell.ts?raw';

describe('core index and additional NSE 1m separation', () => {
  it('retains exactly the 13 explicitly requested core tickers in stable order', () => {
    expect([...CORE_INDEX_SYMBOLS]).toEqual([
      'NIFTY',
      'NIFTY-SYN',
      'NIFTY-SYN+',
      'BANKNIFTY',
      'BANKNIFTY-SYN',
      'MIDCPNIFTY',
      'MIDCPNIFTY-SYN',
      'FINNIFTY',
      'FINNIFTY-SYN',
      'SENSEX',
      'SENSEX-SYN',
      'BANKEX',
      'BANKEX-SYN',
    ]);
    expect(new Set(CORE_INDEX_SYMBOLS).size).toBe(13);
  });

  it('classifies only supplementary non-synthetic NSE equities/indices as 1m', () => {
    expect(symbolSection({ ticker: 'RELIANCE', prefix: 'NSE', type: 'equity', synthetic: false }))
      .toBe('nse_1m');
    expect(symbolSection({ ticker: 'NIFTY100', prefix: 'NSE', type: 'index', synthetic: false }))
      .toBe('nse_1m');
    expect(symbolSection({ ticker: 'NIFTY-SYN+', prefix: 'QNEXT', type: 'index', synthetic: true }))
      .toBe('core');
    expect(symbolSection({ ticker: 'BANKEX', prefix: 'BSE', type: 'index', synthetic: false }))
      .toBe('core');
    expect(symbolSection({ ticker: 'TCS', prefix: 'BSE', type: 'equity', synthetic: false }))
      .toBe('core');
    expect(symbolSection({ ticker: 'CUSTOM-SYN', prefix: 'QNEXT', type: 'index', synthetic: true }))
      .toBe('core');
    expect(symbolSection({ ticker: 'MIDCPNIFTY', prefix: 'NSE', type: 'index', synthetic: false }))
      .toBe('core');
  });

  it('sorts real catalog only; never fabricates missing core symbols', () => {
    const items = [
      { ticker: 'RELIANCE', instrument_id: 'NSE:RELIANCE', description: '', prefix: 'NSE', type: 'equity', currency: 'INR', timezone: 'Asia/Kolkata', calendar_id: 'NSE_EQ', synthetic: false },
      { ticker: 'BANKNIFTY', instrument_id: 'NSE:BANKNIFTY', description: '', prefix: 'NSE', type: 'index', currency: 'INR', timezone: 'Asia/Kolkata', calendar_id: 'NSE_EQ', synthetic: false },
      { ticker: 'NIFTY', instrument_id: 'NSE:NIFTY50', description: '', prefix: 'NSE', type: 'index', currency: 'INR', timezone: 'Asia/Kolkata', calendar_id: 'NSE_EQ', synthetic: false },
    ];
    const sorted = orderVisibleSymbols(items);
    expect(sorted.map((item) => item.ticker)).toEqual(['NIFTY', 'BANKNIFTY', 'RELIANCE']);
    expect(sorted).toHaveLength(items.length);
    expect(items[0].ticker).toBe('RELIANCE');
  });

  it('uses the shared catalog browser and preserves 1m restrictions without a second picker', () => {
    expect(lightweight).toContain('createSymbolSearch(() => this.provider.listCatalog()');
    expect(lightweight).not.toContain("document.createElement('optgroup')");
    expect(lightweight).toContain('config.ticker = entry.instrument_id');
    expect(lightweight).toContain('catalogTimeframe(entry,config.timeframe)');
    expect(lightweight).toContain('this.historyOnly.has(config.ticker)');
    expect(CORE_GROUP_ID).not.toBe(NSE_MINUTE_GROUP_ID);
  });

  it('keeps Ops console sections aligned with actual runtime markets instead of a second static catalog', () => {
    expect(admin).toContain('id="india-market-summary"');
    expect(admin).toContain('for (const market of body.markets ?? [])');
    expect(admin).toContain("if (!['NSE', 'BSE'].includes(market.exchange)) continue");
    expect(admin).toContain("market.symbol + '-SYN', market.synthetic_instrument_id");
    expect(admin).toContain("if (market.symbol === 'NIFTY') ids.push(['NIFTY-SYN+', 'QNEXT:NIFTY-SYN+'])");
    expect(admin).not.toContain('requestedCoreSymbolOrder');
    expect(admin).toContain('id="symbol-universes-card"');
    expect(admin).toContain('id="qnext-nse-minute-universe-list"');
    expect(admin).toContain('feed?.nse_1m');
    expect(admin).toContain('renderNSEMinuteUniverse(body)');
    expect(admin).toContain('Collector disabled or unavailable');
    expect(shell).toContain("setCardView(document.querySelector<HTMLElement>('#symbol-universes-card'), 'market')");
  });
});


it('honors explicit BSE history mode and separates direct markets even with core ticker collisions', () => {
  expect(symbolSection({ticker:'TCS',prefix:'BSE',type:'equity',synthetic:false,data_mode:'historical_1m'})).toBe('nse_1m');
  expect(symbolSection({ticker:'BTC-USDT-SWAP',prefix:'OKX',type:'futures',synthetic:false})).toBe('direct');
  expect(symbolSection({ticker:'NIFTY',prefix:'OTHER',type:'index',synthetic:false})).toBe('direct');
});
