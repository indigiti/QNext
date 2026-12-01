import { registerChartType, registerRendererLayer, type SeriesDataEngineHost } from '@luxalgo/vela/plugin';
import { QNextProvider } from '../../qnext-provider';

export const FOOTPRINT_STYLE = 'qnext-footprint';
export const COMBINED_STYLE = 'qnext-calicells-footprint';
type Row = { price: number; buy: number; sell: number; unknown: number };
type Flow = { coverage: string; bars: { time: number; rows: Row[] }[] };
function parseFlow(value: unknown): Flow {
  const v = value as Partial<Flow> | null;
  if (!v || v.coverage !== 'CAPTURED_PARTIAL' || !Array.isArray(v.bars) || v.bars.length > 240) return { coverage: 'UNAVAILABLE', bars: [] };
  let count = 0;
  for (const b of v.bars) {
    if (!b || !Number.isSafeInteger(b.time) || !Array.isArray(b.rows)) return { coverage: 'UNAVAILABLE', bars: [] };
    count += b.rows.length;
    if (count > 8192 || b.rows.some(r => !r || ![r.price, r.buy, r.sell, r.unknown].every(Number.isFinite) || r.price <= 0 || Math.min(r.buy, r.sell, r.unknown) < 0)) return { coverage: 'UNAVAILABLE', bars: [] };
  }
  return { coverage: v.coverage, bars: v.bars };
}
export function registerCapturedFootprint(): void {
  for (const ID of [FOOTPRINT_STYLE, COMBINED_STYLE]) {
  const combined = ID === COMBINED_STYLE;
  registerChartType({
    id: ID, label: combined ? 'CaliCells + Footprint (Experimental)' : 'Footprint (Captured / Partial)', tickerModifier: false,
    basePainting: 'candles',
    supports: facts => facts.ohlc !== false && facts.volume !== false,
    settings: { title: 'Captured Footprint', rows: [
      { kind: 'toggle', key: 'showProfile', label: 'Captured volume profile', defval: true },
      { kind: 'toggle', key: 'showDelta', label: 'Known delta', defval: true },
    ] },
    dataEngine: () => {
      let host: SeriesDataEngineHost | undefined;
      let timer: ReturnType<typeof setTimeout> | undefined;
      let controller: AbortController | undefined;
      let active = false;
      let generation = 0;
      const halt = () => { active = false; generation++; clearTimeout(timer); controller?.abort(); controller = undefined; };
      const refresh = async () => {
        const h = host;
        if (!active || !h || !h.live) return;
        const g = generation;
        const bars = h.bars();
        const last = bars.at(-1), prior = bars.at(-2);
        const step = last && prior ? last.time - prior.time : 0;
        const provider = h.data.providerInstance('qnext');
        try {
          if (!(provider instanceof QNextProvider) || !last || ![5000,15000,30000,60000,120000,180000,300000].includes(step)) {
            h.pushData({ coverage: 'UNAVAILABLE', bars: [] }); return;
          }
          controller = new AbortController();
          const to = Math.min(Date.now() + 1, last.time + step);
          const from = Math.max(0, last.time - Math.min(step * 119, 3600000 - step));
          if (to <= from) return;
          const value = await provider.getCapturedOrderFlow(h.symbol, from, to, step, controller.signal);
          if (active && g === generation) h.pushData(parseFlow(value));
        } catch {
          if (active && g === generation) h.pushData({ coverage: 'UNAVAILABLE', bars: [] });
        } finally {
          if (active && g === generation) { controller = undefined; timer = setTimeout(() => void refresh(), 5000); }
        }
      };
      return {
        start(h) { host = h; active = true; if (h.live) void refresh(); else h.pushData({ coverage: 'UNAVAILABLE', bars: [] }); },
        suspend: halt,
        resume() { if (!active) { active = true; void refresh(); } },
        stop() { halt(); host = undefined; },
      };
    },
  });
  registerRendererLayer({
    id: ID, placement: 'above-data',
    create: () => {
      let canvas: HTMLCanvasElement | null = null;
      let ctx: CanvasRenderingContext2D | null = null;
      let painted = false;
      return {
        mount(c) { canvas = c; ctx = c.getContext('2d'); },
        destroy() { canvas = null; ctx = null; painted = false; },
        render({ coords, bounds, scale, bars, priceStyle, data, settings, theme }) {
          if (!canvas || !ctx || (!painted && priceStyle !== ID)) return;
          ctx.setTransform(coords.dpr, 0, 0, coords.dpr, 0, 0);
          ctx.clearRect(0, 0, canvas.width / coords.dpr, canvas.height / coords.dpr);
          painted = priceStyle === ID;
          if (!painted) return;
          const flow = data as Flow | undefined;
          const range = coords.visibleLogicalRange();
          const byTime = new Map((flow?.bars ?? []).map(b => [b.time, b.rows]));
          const profile = new Map<number, number>();
          let delta = 0, unknown = 0, total = 0;
          ctx.save(); ctx.beginPath(); ctx.rect(0, bounds.top, coords.width, bounds.height); ctx.clip();
          ctx.font = '10px sans-serif';
          for (let i = Math.max(0, Math.floor(range.from)); i <= Math.min(bars.length - 1, Math.ceil(range.to)); i++) {
            const b = bars[i]!;
            const x = coords.logicalToX(i);
            let previousY = -Infinity;
            for (const row of byTime.get(b.time) ?? []) {
              const sum = row.buy + row.sell + row.unknown;
              total += sum; delta += row.buy - row.sell; unknown += row.unknown;
              profile.set(row.price, (profile.get(row.price) ?? 0) + sum);
              const y = coords.priceToY(row.price, scale, bounds);
              if (!Number.isFinite(y) || Math.abs(y - previousY) < 11 || coords.pxPerBar() < 62) continue;
              previousY = y;
              ctx.textAlign = 'right'; ctx.fillStyle = '#ef4444'; ctx.fillText(row.sell.toPrecision(3), x - 6, y);
              ctx.textAlign = 'left'; ctx.fillStyle = '#22c55e'; ctx.fillText(row.buy.toPrecision(3), x + 6, y);
            }
          }
          if (settings.showProfile !== false && profile.size) {
            let max = 0;
            for (const v of profile.values()) max = Math.max(max, v);
            for (const [price, volume] of profile) {
              const y = coords.priceToY(price, scale, bounds);
              const w = 0.18 * coords.width * volume / max;
              ctx.fillStyle = volume === max ? '#d97706' : 'rgba(56,189,248,.40)';
              ctx.fillRect(coords.width - w, y - 1, w, 2);
            }
          }
          ctx.textAlign = 'left'; ctx.fillStyle = theme.textColor;
          ctx.fillText(total > 0 ? 'Captured OKX executions • PARTIAL • zoom for rows' : 'Footprint unavailable • actual OHLC only', 8, bounds.top + 15);
          if (combined) ctx.fillText('CaliCells readings unavailable', 8, bounds.top + 43);
          if (total > 0 && settings.showDelta !== false) ctx.fillText(`Visible known delta ${delta.toPrecision(4)} • unknown ${unknown.toPrecision(4)}`, 8, bounds.top + 29);
          ctx.restore();
        },
      };
    },
  });
  }
}
