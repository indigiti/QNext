import { registerChartType, registerRendererLayer } from '@luxalgo/vela/plugin';
import type { RendererLayerArgs, ChartTypeDefinition } from '@luxalgo/vela/plugin';
import { projectCaliCell, litCellCount } from './model';
import { createReadingEngine, EMPTY_READINGS, type ReadingMap, type ResearchReading } from './readings';

export const CALICELLS_STYLE = 'qnext-calicells';
export const cellSettings: NonNullable<NonNullable<ChartTypeDefinition['settings']>['rows']> = [
  { kind: 'number', key: 'cellOpacity', label: 'Cell opacity (%)', defval: 95, min: 10, max: 100, step: 5 },
  { kind: 'toggle', key: 'showStatus', label: 'Show model status', defval: true },
];

// The same painter is used by both native CaliCells styles. The canonical
// series stays untransformed for Pine, drawings, alerts and history.
export function paintCaliCells(ctx: CanvasRenderingContext2D, args: RendererLayerArgs, readings: ReadingMap, statusY = 15): void {
  const { coords, bounds, scale, bars } = args;
  if (!bars.length || bounds.height <= 0) return;
  const cutoff = Date.now();
  const range = coords.visibleLogicalRange();
  const from = Math.max(0, Math.floor(range.from));
  const to = Math.min(bars.length - 1, Math.ceil(range.to));
  const w = Math.max(1, Math.min(40, coords.bodySpacing() * 0.72));
  const opacity = typeof args.settings.cellOpacity === 'number' && Number.isFinite(args.settings.cellOpacity) ? Math.max(0.1, Math.min(1, args.settings.cellOpacity / 100)) : 0.95;
  let hasReadings = false;
  let latest: ResearchReading | undefined;
  ctx.save();
  ctx.beginPath();
  ctx.rect(0, bounds.top, coords.width, bounds.height);
  ctx.clip();
  for (let i = from; i <= to; i++) {
    const b = bars[i]!;
    const reading = readings.get(b.time);
    const c = projectCaliCell(b, reading, cutoff);
    const x = coords.logicalToX(i);
    const yo = coords.priceToY(c.open, scale, bounds);
    const yc = coords.priceToY(c.close, scale, bounds);
    const yh = coords.priceToY(c.high, scale, bounds);
    const yl = coords.priceToY(c.low, scale, bounds);
    if (![x, yo, yc, yh, yl].every(Number.isFinite)) continue;
    const color = c.close >= c.open ? '#22c55e' : '#ef4444';
    ctx.fillStyle = color;
    ctx.fillRect(x - 0.5, Math.min(yh, yl), 1, Math.max(1, Math.abs(yl - yh)));
    const top = Math.min(yo, yc);
    const height = Math.max(1, Math.abs(yc - yo));
    const left = x - w / 2;
    if (c.reversalProbability === null) {
      ctx.globalAlpha = 0.65;
      ctx.fillRect(left, top, w, height);
      ctx.globalAlpha = 1;
      continue;
    }
    hasReadings = true;
    latest = reading;
    ctx.globalAlpha = 0.22;
    ctx.fillRect(left, top, w, height);
    ctx.globalAlpha = 1;
    const columns = Math.max(1, Math.min(3, Math.floor(w / 4)));
    const rows = Math.max(1, Math.min(24, Math.floor(height / 4)));
    const count = columns * rows;
    const lit = litCellCount(c.reversalProbability, count);
    const cw = w / columns, ch = height / rows;
    for (let k = 0; k < count; k++) {
      const row = Math.floor(k / columns);
      const y = top + (c.close >= c.open ? rows - 1 - row : row) * ch;
      ctx.globalAlpha = k < lit ? opacity : 0.13;
      ctx.fillRect(left + (k % columns) * cw, y, Math.max(0.5, cw - 1), Math.max(0.5, ch - 1));
    }
    ctx.globalAlpha = 1;
  }
  ctx.font = '11px sans-serif';
  ctx.fillStyle = args.theme.textColor;
  const label = hasReadings && latest
    ? (args.settings.showStatus === false ? 'CaliCells • empirical / uncalibrated' : `CaliCells • empirical / uncalibrated • n=${latest.sampleCount} • holdout Brier ${latest.brier.toFixed(3)}`)
    : 'CaliCells • readings unavailable — actual OHLC';
  ctx.textAlign = 'left';
  ctx.fillText(label, 8, bounds.top + statusY);
  
  ctx.restore();
}

export function registerCaliCells(): void {
  registerChartType({
    id: CALICELLS_STYLE, label: 'CaliCells (Experimental)',
    icon: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor"><path d="M12 2v4m0 12v4"/><rect x="6" y="6" width="12" height="12" rx="1"/><path d="M12 6v12M6 12h12"/></svg>',
    basePainting: 'none', tickerModifier: false,
    settings: { title: 'CaliCells', rows: cellSettings },
    supports: facts => facts.ohlc !== false,
    dataEngine: createReadingEngine,
  });
  registerRendererLayer({
    id: CALICELLS_STYLE, placement: 'above-data',
    create: () => {
      let canvas: HTMLCanvasElement | null = null;
      let ctx: CanvasRenderingContext2D | null = null;
      let painted = false;
      return {
        mount(target) { canvas = target; ctx = target.getContext('2d'); },
        destroy() { canvas = null; ctx = null; painted = false; },
        render(args: RendererLayerArgs) {
          if (!canvas || !ctx || (!painted && args.priceStyle !== CALICELLS_STYLE)) return;
          const { coords } = args;
          ctx.setTransform(coords.dpr, 0, 0, coords.dpr, 0, 0);
          ctx.clearRect(0, 0, canvas.width / coords.dpr, canvas.height / coords.dpr);
          painted = args.priceStyle === CALICELLS_STYLE;
          if (painted) paintCaliCells(ctx, args, args.data instanceof Map ? args.data : EMPTY_READINGS);
        },
      };
    },
  });
}
