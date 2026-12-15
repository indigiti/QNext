import { describe, expect, it, vi } from 'vitest';
import type { IndicatorModel, ExecutionHandlers, ScriptingEngine } from '@luxalgo/vela/plugin';
import { applyIndicatorPriceLabels, withIndicatorPriceLabels, readIndicatorPriceLabels, saveIndicatorPriceLabels } from '../src/vela-price-labels';
import { QNEXT_RENDER_RANGE, tagNativeRenderRange } from '../src/charts/qnext-renderer-range';

function model(value = 101): IndicatorModel {
  return {
    id: 'study', title: 'Overlay', overlay: true, paneHint: 'price',
    series: [
      { id: 'ema', title: 'EMA', paneId: '', kind: 'line', points: [{ time: 1000, value }], style: { color: '#3366ff', width: 1, lineStyle: 'solid' }, display: {priceScale:true, pane:true, legend:true, dataWindow:true} },
      { id: 'hidden', title: 'Helper', paneId: '', kind: 'line', points: [{ time: 1000, value }], style: { color: '#3366ff', width: 1, lineStyle: 'solid' }, display: { pane: false, priceScale: false, legend: false, dataWindow: false } },
    ],
    fills: [], backgrounds: [], priceLines: [], inputs: [], inputValues: {},
  };
}
describe('stable overlay price-scale label policy', () => {
  it('suppresses implicit and visible labels on every revision without touching geometry', () => {
    for (const value of [100, 101, 102, 99]) {
      const raw = model(value);
      const guarded = applyIndicatorPriceLabels(raw, false);
      expect(guarded.series.every(s => s.display?.priceScale === false)).toBe(true);
      expect(guarded.series[0]!.display).toEqual({ priceScale: false, legend: true, pane: true, dataWindow:true });
      expect(guarded.series[0]).toMatchObject({ points: [{ time: 1000, value }] });
      expect(guarded.series[1]).toBe(raw.series[1]);
      expect(guarded.fills).toBe(raw.fills);
      expect(guarded.priceLines).toBe(raw.priceLines);
      expect(raw.series[0]!.display?.priceScale).toBe(true);
      expect(applyIndicatorPriceLabels(guarded, false)).toBe(guarded);
      const implicit = {...raw, series: raw.series.map(s => ({...s, display:undefined}))};
      expect(applyIndicatorPriceLabels(implicit, false).series.every(s => s.display?.priceScale === false)).toBe(true);
    }
  });
  it('preserves native dirty-range identity, point references and lazy getters', () => {
    const raw = model();
    const token = tagNativeRenderRange(raw, undefined, 1000, 1000, ['hidden']);
    const read = vi.fn(() => []);
    Object.defineProperty(raw, 'qnextTestLazy', { get: read, enumerable: true });
    const guarded = applyIndicatorPriceLabels(raw, false);
    expect(Object.getOwnPropertyDescriptor(guarded, QNEXT_RENDER_RANGE)?.value.token).toBe(token);
    expect(Object.getOwnPropertyDescriptor(guarded, QNEXT_RENDER_RANGE)?.enumerable).toBe(false);
    expect(Object.getOwnPropertyDescriptor(guarded, 'qnextTestLazy')?.get).toBe(read);
    expect(read).not.toHaveBeenCalled();
    expect((guarded.series[0] as {points: unknown}).points).toBe((raw.series[0] as {points: unknown}).points);
  });
  it('honors opt-in and leaves independent panes unchanged', () => {
    const raw = model();
    expect(applyIndicatorPriceLabels(raw, true)).toBe(raw);
    expect(raw.series[1]!.display?.priceScale).toBe(false);
    const pane: IndicatorModel = { ...raw, overlay: false, paneHint: 'new' };
    expect(applyIndicatorPriceLabels(pane, false)).toBe(pane);
  });
  it('guards initial and repeated models including a replacement session without changing other sinks', async () => {
    let callbacks: ExecutionHandlers | undefined;
    const session = { stop: vi.fn(), update: vi.fn(), notifyBars: vi.fn(), setVisibleRange: vi.fn() };
    const engine: ScriptingEngine = {
      language: 'pine', capabilities: { streaming: true, visibleRange: true, inputs: true },
      prepare: async () => ({ language: 'pine', inputs: [], meta: { title: 'Overlay', overlay: true }, reactsToViewport: false, token: null }),
      execute: (_request, handlers) => { callbacks = handlers; return session; },
    };
    const guarded = withIndicatorPriceLabels(engine, false);
    const prepared = await guarded.prepare('script', 'study');
    const onModel = vi.fn(), onAlert = vi.fn(), onError = vi.fn();
    const request = { prepared, market: { symbol: 'NSE:NIFTY', timeframe: '5s' }, bars: [], mode: 'live' as const };
    for (let run = 0; run < 2; run++) {
      expect(guarded.execute(request, { onModel, onAlert, onError })).toBe(session);
      for (const value of [100, 101, 102]) callbacks?.onModel(model(value));
      expect(callbacks?.onAlert).toBe(onAlert);
      expect(callbacks?.onError).toBe(onError);
      session.stop();
    }
    expect(onModel).toHaveBeenCalledTimes(6);
    for (const [snapshot] of onModel.mock.calls) {
      expect(snapshot.series.every((s: IndicatorModel['series'][number]) => s.display?.priceScale === false)).toBe(true);
    }
    expect(withIndicatorPriceLabels(engine, true)).toBe(engine);
  });
  it('defaults off, stores opt-in and tolerates blocked storage', () => {
    const values = new Map<string, string>();
    const storage = { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value); } };
    expect(readIndicatorPriceLabels(storage)).toBe(false);
    expect(saveIndicatorPriceLabels(true, storage)).toBe(true);
    expect(readIndicatorPriceLabels(storage)).toBe(true);
    expect(saveIndicatorPriceLabels(false, storage)).toBe(true);
    expect(readIndicatorPriceLabels(storage)).toBe(false);
    const blocked = { getItem: () => { throw Error('blocked'); }, setItem: () => { throw Error('blocked'); } };
    expect(readIndicatorPriceLabels(blocked)).toBe(false);
    expect(saveIndicatorPriceLabels(true, blocked)).toBe(false);
  });
});
