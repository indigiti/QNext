import { describe, expect, it, vi } from 'vitest';

import {
  QNextIndicatorEngine,
  calculateAdaptiveEma,
  createAdaptiveEmaCalculator,
  type AdaptiveEmaDefaults,
} from '../src/qnext-indicator-engine';

const settings: AdaptiveEmaDefaults = {
  priceSource: 'close',
  emaLength: 2,
  lookbackPeriod: 2,
  stddevMultiplier: 0.1,
  atrLength: 2,
  atrMultiplier: 0.1,
  upColor: '#00ffaa',
  downColor: '#ff0000',
  colorBars: true,
};

describe('QNextIndicatorEngine', () => {
  it('calculates persistent long/short trend state from EMA, SD and ATR filters', () => {
    const bars = [10, 10, 20, 30, 5].map((close, index) => ({
      time: index + 1,
      open: close,
      high: close + 1,
      low: close - 1,
      close,
    }));

    const result = calculateAdaptiveEma(bars, settings);

    expect(result.ema).toHaveLength(bars.length);
    expect(result.stddev[0]).toBeNull();
    expect(result.atr[0]).toBeNull();
    expect(result.trend).toContain(1);
    expect(result.trend.at(-1)).toBe(-1);
  });

  it('prepares the managed QNext definition and emits an overlay model with fill and bar colors', async () => {
    const engine = new QNextIndicatorEngine();
    const source = JSON.stringify({
      schema: 'QNEXT.INDICATOR/1',
      id: 'adaptive-ema-qalg',
      name: 'Adaptive EMA [QALG]',
      kind: 'adaptive-ema-qalg',
      defaults: settings,
    });
    const prepared = await engine.prepare(source, 'instance-1');

    expect(prepared.meta).toMatchObject({
      title: 'Adaptive EMA [QALG]',
      overlay: true,
    });
    expect(prepared.inputs.some((input) => input.key === 'atrMultiplier')).toBe(true);

    const handlers = {
      onModel: vi.fn(),
      onDone: vi.fn(),
    };
    const bars = [10, 10, 20, 30, 5].map((close, index) => ({
      time: index + 1,
      open: close,
      high: close + 1,
      low: close - 1,
      close,
    }));

    const session = engine.execute({
      prepared,
      market: { symbol: 'NIFTY', timeframe: '1m' },
      bars,
      getBars: () => bars,
      mode: 'static',
    }, handlers);

    expect(handlers.onModel).toHaveBeenCalledTimes(1);
    const model = handlers.onModel.mock.calls[0]![0];
    expect(model.title).toBe('Adaptive EMA [QALG]');
    expect(model.series).toHaveLength(2);
    expect(model.fills).toHaveLength(1);
    expect(model.barColors.length).toBeGreaterThan(0);

    expect(session.getContext).toBeTypeOf('function');
    const context = await session.getContext!([
      'plots',
      'variables',
    ] as never);
    expect(context?.plots).toHaveProperty('EMA');
    expect(context?.plots).toHaveProperty('ATR');
    expect(context?.plots).toHaveProperty('TREND');
    expect(context?.plots).toHaveProperty('EMA_DISTANCE_PCT');
    expect(context?.plots).toHaveProperty('EMA_SLOPE_PCT');
    expect(context?.variables).toMatchObject({
      trend: -1,
      intelligenceFeatureContract: 1,
    });

    session.stop();
  });
});

describe('AP8 incremental native indicator parity', () => {
  it('reuses exact unchanged data and recomputes every affected suffix including in-place revisions', () => {
    const cache = createAdaptiveEmaCalculator();
    const opts = {...settings, emaLength: 7, lookbackPeriod: 9, atrLength: 5};
    const bars = Array.from({length:120}, (_,i) => {
      const close = 100 + Math.sin(i/3)*7 + i/10;
      return {time:i*5000,open:close-0.2,high:close+1,low:close-1,close};
    });
    const check = (input = opts) => {
      const actual = cache.calculate(bars,input);
      expect(actual).toEqual(calculateAdaptiveEma(bars,input));
      return actual;
    };
    const first = check();
    expect(check()).toBe(first);
    expect(check({...opts,upColor:'#112233',colorBars:false})).toBe(first);
    bars[bars.length-1]!.close += 0.4;
    const forming = check();
    expect(forming).not.toBe(first);
    expect(first).not.toEqual(forming);
    bars.push({...bars[bars.length-1]!,time:bars.length*5000});
    check();
    bars[31]!.high += 10;
    check();
    bars[1]!.close += 3;
    check();
    bars.unshift({time:-5000,open:90,high:92,low:89,close:91});
    check();
    bars.splice(40);
    check();
    for (const source of ['open','high','low','close','hl2','hlc3','ohlc4']) {
      check({...opts,priceSource:source,atrLength:11,lookbackPeriod:12});
      bars[17]!.open += 0.01;
      check({...opts,priceSource:source,atrLength:11,lookbackPeriod:12});
    }
    bars.splice(2);
    check();
    bars.push({time:15000,open:90,high:92,low:89,close:91});
    check();
    bars.length = 0;
    check();
    cache.clear();
    expect(check()).toEqual(calculateAdaptiveEma([],opts));
  });

  it('keeps the exact original two-pass standard deviation arithmetic', () => {
    const bars = Array.from({length:100}, (_,i) => {
      const close = 25000 + Math.sin(i/7)*0.05;
      return {time:i*5000,open:close,high:close+1,low:close-1,close};
    });
    const opts = {...settings,lookbackPeriod:17};
    const result = calculateAdaptiveEma(bars,opts);
    const reference = result.ema.map((_,i) => {
      if (i+1 < opts.lookbackPeriod) return null;
      const window = result.ema.slice(i+1-opts.lookbackPeriod,i+1);
      const mean = window.reduce((s,v)=>s+v,0)/window.length;
      return Math.sqrt(window.reduce((s,v)=>s+(v-mean)**2,0)/window.length);
    });
    expect(result.stddev).toEqual(reference);
  });
});


describe('native indicator render and diagnostic allocation', () => {
  it('does not emit identical live models, preserves corrections and materializes stable contexts on request', async () => {
    const engine = new QNextIndicatorEngine();
    const prepared = await engine.prepare(JSON.stringify({
      schema: 'QNEXT.INDICATOR/1', id: 'adaptive-ema-qalg', name: 'Adaptive EMA',
      kind: 'adaptive-ema-qalg', defaults: settings,
    }), 'allocation-test');
    const bars = Array.from({length: 2000}, (_, i) => {
      const close = 100 + Math.sin(i / 7) * 5;
      return {time: i * 5000, open: close, high: close + 1, low: close - 1, close, volume: 1};
    });
    const handlers = {onModel: vi.fn(), onError: vi.fn()};
    const session = engine.execute({
      prepared, market: {symbol: 'NIFTY', timeframe: '5s'},
      bars, getBars: () => bars, mode: 'live',
    }, handlers);
    for (let i = 0; i < 100; i++) session.notifyBars();
    bars[1999]!.volume = 100;
    session.notifyBars();
    expect(handlers.onModel).toHaveBeenCalledTimes(1);
    const metadata = await session.getContext!(['variables'] as never);
    expect(metadata?.plots).toBeUndefined();
    const original = calculateAdaptiveEma(bars, settings);
    // An unnotified mutable provider change must not change the last published context.
    bars[1999]!.close += 2;
    const oldContext = await session.getContext!();
    expect(oldContext?.plots?.EMA?.at(-1)?.value).toBe(original.ema.at(-1));
    expect((await session.getContext!())?.plots).toBe(oldContext?.plots);
    session.notifyBars();
    expect(handlers.onModel).toHaveBeenCalledTimes(2);
    const fresh = await session.getContext!();
    expect(fresh?.plots?.EMA?.at(-1)?.value).toBe(calculateAdaptiveEma(bars, settings).ema.at(-1));
    expect(oldContext?.plots?.EMA?.at(-1)?.value).toBe(original.ema.at(-1));
    session.update({upColor: '#112233'});
    expect(handlers.onModel).toHaveBeenCalledTimes(3);
    bars[4]!.high += 4;
    session.notifyBars('complete');
    expect(handlers.onModel).toHaveBeenCalledTimes(4);
    expect(handlers.onError).not.toHaveBeenCalled();
    session.stop();
    session.notifyBars();
    expect(handlers.onModel).toHaveBeenCalledTimes(4);
    expect(await session.getContext!()).toBeNull();
  });
});
