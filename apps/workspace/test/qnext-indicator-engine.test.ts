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


describe('IP native context allocation', () => {
  it('lazily snapshots plots with stable times and values across mutable live bars', async () => {
    const engine = new QNextIndicatorEngine();
    const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'lazy');
    const bars = [10, 12, 15].map((close, i) => ({time:i+1,open:close,high:close+1,low:close-1,close}));
    const handlers = {onModel:vi.fn()};
    const session = engine.execute({prepared, market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
    const context = await session.getContext!();
    expect(Object.getOwnPropertyDescriptor(context!, 'plots')?.get).toBeTypeOf('function');
    const selected = await session.getContext!(['variables'] as never);
    expect(selected).not.toHaveProperty('plots');
    bars[0]!.time = 99; bars[0]!.close = 50;
    expect(context?.plots.PRICE[0]).toEqual({time:1,value:10});
    expect(context?.plots).toBe(context?.plots);
    session.stop();
    expect(await session.getContext!()).toBeNull();
  });
});


describe('IP unchanged native model deduplication', () => {
  it('skips only identical live updates, retains revisions and explicit input updates', async () => {
    const engine = new QNextIndicatorEngine();
    const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'dedup');
    const bars = [10, 12, 15].map((close, i) => ({time:i+1,open:close,high:close+1,low:close-1,close,volume:1}));
    const handlers = {onModel:vi.fn()};
    const session = engine.execute({prepared, market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
    const first = handlers.onModel.mock.calls[0]![0];
    session.notifyBars('update' as Parameters<typeof session.notifyBars>[0]);
    bars[2]!.volume++;
    session.notifyBars('update' as Parameters<typeof session.notifyBars>[0]);
    expect(handlers.onModel).toHaveBeenCalledTimes(1);
    bars[0]!.high += 2;
    session.notifyBars('update' as Parameters<typeof session.notifyBars>[0]);
    expect(handlers.onModel).toHaveBeenCalledTimes(1);
    expect((await session.getContext!())?.plots.PRICE.map(p=>p.value)).toEqual([10,12,15]);
    bars[0]!.close += 1;
    session.notifyBars('update' as Parameters<typeof session.notifyBars>[0]);
    expect(handlers.onModel).toHaveBeenCalledTimes(2);
    session.update({upColor:'#112233'});
    expect(handlers.onModel).toHaveBeenCalledTimes(3);
    expect(first.inputValues.upColor).toBe(settings.upColor);
    session.notifyBars('complete');
    expect(handlers.onModel).toHaveBeenCalledTimes(4);
    session.stop();
  });
});


it('reuses immutable numeric series on threshold-only changes without reusing trend', () => {
  const bars = Array.from({length:1500},(_,i)=>{const close=100+Math.sin(i/13)*10;return {time:i*5000,open:close,high:close+1,low:close-1,close};});
  const calc = createAdaptiveEmaCalculator();
  const first = calc.calculate(bars,settings);
  const changed = {...settings,atrMultiplier:4,stddevMultiplier:3};
  const second = calc.calculate(bars,changed);
  expect(second).toEqual(calculateAdaptiveEma(bars,changed));
  for (const key of ['source','ema','atr','stddev'] as const) expect(second[key]).toBe(first[key]);
  expect(second.trend).not.toBe(first.trend);
  bars[4]!.high += 3;
  expect(calc.calculate(bars,settings)).toEqual(calculateAdaptiveEma(bars,settings));
  calc.clear();
});


it('refreshes native model immediately for a historical prepend while skipping an identical backfill', async () => {
  const engine = new QNextIndicatorEngine();
  const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'history');
  const bars = [{time:5,open:10,high:11,low:9,close:10}];
  const handlers = {onModel:vi.fn()};
  const session = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  session.notifyBars('backfill');
  expect(handlers.onModel).toHaveBeenCalledTimes(1);
  bars.unshift({time:0,open:8,high:9,low:7,close:8});
  session.notifyBars('backfill');
  expect(handlers.onModel).toHaveBeenCalledTimes(2);
  expect((await session.getContext!())?.plots.EMA).toHaveLength(2);
  session.stop();
});


it('single-pass native model preserves series, fills, colors and prior snapshots', async () => {
  const engine = new QNextIndicatorEngine();
  const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'render');
  const bars = Array.from({length:100},(_,i)=>{const close=100+Math.sin(i/3)*10;return {time:i*5000,open:close,high:close+1,low:close-1,close};});
  const handlers = {onModel:vi.fn()};
  const session = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  const first = handlers.onModel.mock.calls[0]![0];
  const context = await session.getContext!();
  const result = calculateAdaptiveEma(bars,settings);
  expect(first.series[0].points.map((p:{value:number})=>p.value)).toEqual(result.ema);
  expect(first.series[1].points.map((p:{value:number})=>p.value)).toEqual(result.source);
  expect(first.fills[0].colors).toHaveLength(bars.length);
  expect(first.barColors).toEqual(bars.flatMap((b,i)=>result.trend[i]===0?[]:[{time:b.time,color:result.trend[i]>0?settings.upColor:settings.downColor}]));
  session.update({colorBars:false,upColor:'#112233'});
  expect(handlers.onModel.mock.calls[1]![0].barColors).toEqual([]);
  bars[0]!.time = -5000;
  session.notifyBars('backfill');
  expect(context?.plots.EMA[0]?.time).toBe(0);
  expect(first.series[0].points[0].time).toBe(0);
  session.stop();
});

it('detects in-place setting changes without serializing settings on every live update', () => {
  const cache = createAdaptiveEmaCalculator();
  const opts = {...settings};
  const bars = Array.from({length:100},(_,i)=>{const close=100+Math.sin(i/3)*10;return {time:i*5000,open:close,high:close+1,low:close-1,close};});
  const first = cache.calculate(bars,opts);
  expect(cache.calculate(bars,opts)).toBe(first);
  opts.atrMultiplier += 1;
  const next = cache.calculate(bars,opts);
  expect(next).toEqual(calculateAdaptiveEma(bars,opts));
  expect(next.ema).toBe(first.ema);
  opts.emaLength += 1;
  expect(cache.calculate(bars,opts)).toEqual(calculateAdaptiveEma(bars,opts));
});

it('reuses only proven unchanged native plot objects and preserves prior models', async () => {
  const engine = new QNextIndicatorEngine();
  const prepared = await engine.prepare(JSON.stringify({
    schema: 'QNEXT.INDICATOR/1', id: 'adaptive-ema-qalg', name: 'Adaptive EMA',
    kind: 'adaptive-ema-qalg', defaults: settings,
  }), 'reuse-fixture');
  const bars = Array.from({length: 100}, (_, i) => {
    const close = 100 + Math.sin(i / 3) * 4;
    return {time: i + 1, open: close, high: close + 1, low: close - 1, close};
  });
  const handlers = {onModel: vi.fn(), onError: vi.fn()};
  const session = engine.execute({
    prepared, market: {symbol: 'NIFTY', timeframe: '1m'},
    bars, getBars: () => bars, mode: 'live',
  }, handlers);
  const first = handlers.onModel.mock.calls[0]![0];
  const oldLast = {...first.series[0].points[99]};
  bars[99]!.close += 0.25;
  session.notifyBars?.('complete');
  const next = handlers.onModel.mock.calls.at(-1)![0];
  expect(next.series[0].points[0]).toBe(first.series[0].points[0]);
  expect(next.series[0].points[99]).not.toBe(first.series[0].points[99]);
  expect(first.series[0].points[99]).toEqual(oldLast);
  expect(next.series[0].points.map((point: {value: number}) => point.value)).toEqual(calculateAdaptiveEma(bars, settings).ema);
  const beforeCorrection = calculateAdaptiveEma(bars, settings);
  bars[20]!.high += 2;
  session.notifyBars?.('complete');
  const corrected = handlers.onModel.mock.calls.at(-1)![0];
  const afterCorrection = calculateAdaptiveEma(bars, settings);
  expect(corrected.series[0].points[19]).toBe(next.series[0].points[19]);
  if (Object.is(beforeCorrection.ema[20], afterCorrection.ema[20]) &&
      Object.is(beforeCorrection.trend[20], afterCorrection.trend[20])) {
    expect(corrected.series[0].points[20]).toBe(next.series[0].points[20]);
  } else {
    expect(corrected.series[0].points[20]).not.toBe(next.series[0].points[20]);
  }
  expect(handlers.onError).not.toHaveBeenCalled();
  session.stop();
});

it('preserves exact incremental math when threshold changes coincide with append, correction and truncation', () => {
  const calc = createAdaptiveEmaCalculator();
  const bars = Array.from({length:1500},(_,i)=>{const close=100+Math.sin(i/13)*10;return {time:i*5000,open:close,high:close+1,low:close-1,close};});
  const initial = calc.calculate(bars, settings);
  const previousLast = initial.ema.at(-1);
  bars.push({...bars.at(-1)!,time:bars.length*5000,close:99});
  const changed = {...settings,atrMultiplier:4,stddevMultiplier:3};
  expect(calc.calculate(bars,changed)).toEqual(calculateAdaptiveEma(bars,changed));
  expect(calc.unchangedPrefix).toBe(0);
  expect(initial.ema).toHaveLength(1500);
  expect(initial.ema.at(-1)).toBe(previousLast);
  bars[47]!.high += 5;
  expect(calc.calculate(bars,settings)).toEqual(calculateAdaptiveEma(bars,settings));
  bars.length = 500;
  expect(calc.calculate(bars,changed)).toEqual(calculateAdaptiveEma(bars,changed));
  calc.clear();
});

it('reuses unchanged complete models and price geometry on style or trend threshold updates', async () => {
  const engine = new QNextIndicatorEngine();
  const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'geometry-reuse');
  const bars = Array.from({length:100},(_,i)=>{const close=100+Math.sin(i/3)*10;return {time:i*5000,open:close,high:close+1,low:close-1,close};});
  const handlers = {onModel:vi.fn(),onError:vi.fn()};
  const session = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  const first = handlers.onModel.mock.calls[0]![0];
  session.notifyBars('complete');
  const same = handlers.onModel.mock.calls.at(-1)![0];
  expect(same.series[0].points).toBe(first.series[0].points);
  expect(same.series[1].points).toBe(first.series[1].points);
  expect(same.fills[0].colors).toBe(first.fills[0].colors);
  expect(same.barColors).toBe(first.barColors);
  session.update({upColor:'#112233',atrMultiplier:4});
  const styled = handlers.onModel.mock.calls.at(-1)![0];
  expect(styled.series[0].points).not.toBe(first.series[0].points);
  expect(styled.series[1].points).toBe(first.series[1].points);
  bars[45]!.close += 0.25;
  session.notifyBars('complete');
  const corrected = handlers.onModel.mock.calls.at(-1)![0];
  expect(corrected.series[1].points[44]).toBe(styled.series[1].points[44]);
  expect(corrected.series[1].points[45]).not.toBe(styled.series[1].points[45]);
  expect(corrected.series[0].points.map((point:{value:number})=>point.value)).toEqual(calculateAdaptiveEma(bars,{...settings,atrMultiplier:4}).ema);
  expect(first.series[1].points[45].value).not.toBe(bars[45]!.close);
  expect(handlers.onError).not.toHaveBeenCalled();
  session.stop();
});

it('keeps price geometry when a high-only revision changes ATR but not the selected close', async () => {
  const engine = new QNextIndicatorEngine();
  const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:{...settings,priceSource:'close'}}), 'independent-geometry');
  const bars = Array.from({length:1000},(_,i)=>{const close=100+Math.sin(i/3)*10;return {time:i*5000,open:close,high:close+1,low:close-1,close};});
  const handlers = {onModel:vi.fn(),onError:vi.fn()};
  const session = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  try {
    const first = handlers.onModel.mock.calls[0]![0];
    const oldContext = await session.getContext!();
    bars[990]!.high += 10;
    session.notifyBars();
    const revised = handlers.onModel.mock.calls.at(-1)![0];
    expect(revised.series[1].points).toBe(first.series[1].points);
    const expected = calculateAdaptiveEma(bars,{...settings,priceSource:'close'});
    expect((await session.getContext!())?.plots.ATR.map(p=>p.value)).toEqual(expected.atr);
    expect(oldContext?.plots.ATR[990]?.value).not.toBe(expected.atr[990]);
    session.update({priceSource:'high'});
    const changed = handlers.onModel.mock.calls.at(-1)![0];
    expect(changed.series[1].points).not.toBe(revised.series[1].points);
    expect(changed.series[1].points[990].value).toBe(bars[990]!.high);
    expect(first.series[1].points[990].value).toBe(bars[990]!.close);
    expect(handlers.onError).not.toHaveBeenCalled();
  } finally { session.stop(); }
});


it('reuses complete styled arrays on diagnostic-only revisions without hiding updated ATR', async () => {
  const engine = new QNextIndicatorEngine();
  const opts = {...settings, priceSource:'close'};
  const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:opts}), 'diagnostic-only');
  const bars = Array.from({length:1000},(_,i)=>({time:i*5000,open:100,high:101,low:99,close:100}));
  const handlers = {onModel:vi.fn(),onError:vi.fn()};
  const session = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  try {
    const first = handlers.onModel.mock.calls[0]![0];
    const oldContext = await session.getContext!();
    bars[990]!.high += 10;
    session.notifyBars();
    const revised = handlers.onModel.mock.calls.at(-1)![0];
    expect(handlers.onModel).toHaveBeenCalledTimes(1);
    expect(revised).toBe(first);
    expect(revised.series[0].points).toBe(first.series[0].points);
    expect(revised.series[1].points).toBe(first.series[1].points);
    expect(revised.fills[0].colors).toBe(first.fills[0].colors);
    expect(revised.barColors).toBe(first.barColors);
    const expected = calculateAdaptiveEma(bars, opts);
    expect((await session.getContext!())?.plots.ATR.map(p=>p.value)).toEqual(expected.atr);
    expect(oldContext?.plots.ATR[990]?.value).not.toBe(expected.atr[990]);
    bars[999]!.close += .25;
    session.notifyBars();
    const changed = handlers.onModel.mock.calls.at(-1)![0];
    expect(changed.series[0].points[998]).toBe(first.series[0].points[998]);
    expect(changed.series[0].points[999]).not.toBe(first.series[0].points[999]);
    expect(handlers.onError).not.toHaveBeenCalled();
  } finally {session.stop();}
});


it('uses live native capability and exact range tokens, revalidating historical corrections', async () => {
  let revision=0;
  const engine=new QNextIndicatorEngine(()=>revision);
  expect(engine.capabilities.streaming).toBe(true);
  const prepared=await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'range');
  const bars=Array.from({length:100},(_,i)=>({time:(i+1)*5000,open:100,high:102,low:98,close:100}));
  const handlers={onModel:vi.fn(),onError:vi.fn()};
  const active=engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  const key=Symbol.for('qnext.renderer.range.v1');
  try {
    const first=handlers.onModel.mock.calls[0]![0];
    bars.at(-1)!.close=101;
    active.notifyBars();
    const next=handlers.onModel.mock.calls.at(-1)![0];
    expect(next[key].previous).toBe(first[key].token);
    expect(next[key].from).toBe(bars.at(-1)!.time);
    expect(next[key].to).toBe(bars.at(-1)!.time);
    expect(first.series[0].points.at(-1).value).toBe(100);
    bars[4]!.close=99;
    revision++;
    active.notifyBars();
    const correction=handlers.onModel.mock.calls.at(-1)![0];
    expect(correction[key].from).toBe(bars[4]!.time);
    expect(correction.series[0].points.map((p:{value:number})=>p.value)).toEqual(calculateAdaptiveEma(bars,settings).ema);
    expect(handlers.onError).not.toHaveBeenCalled();
  } finally {active.stop();}
});

it('reuses the native immutable prefix on fenced append and retains prior model geometry', async () => {
  let revision = 0;
  const engine = new QNextIndicatorEngine(() => revision);
  const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg',defaults:settings}), 'append-range');
  const bars = Array.from({length:100},(_,i)=>({time:(i+1)*5000,open:100,high:102,low:98,close:100}));
  const handlers = {onModel:vi.fn(),onError:vi.fn()};
  const active = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,getBars:()=>bars,mode:'live'},handlers);
  try {
    const before = handlers.onModel.mock.calls[0]![0];
    bars[99]!.close = 101;
    bars.push({...bars[99]!,time:505000});
    active.notifyBars();
    const after = handlers.onModel.mock.calls.at(-1)![0];
    expect(after.series[0].points[98]).toBe(before.series[0].points[98]);
    expect(before.series[0].points).toHaveLength(100);
    expect(after.series[0].points.map((p:{value:number})=>p.value)).toEqual(calculateAdaptiveEma(bars,settings).ema);
    bars[4]!.close=99;
    revision++;
    active.notifyBars();
    expect(handlers.onModel.mock.calls.at(-1)![0].series[0].points.map((p:{value:number})=>p.value)).toEqual(calculateAdaptiveEma(bars,settings).ema);
    expect(handlers.onError).not.toHaveBeenCalled();
  } finally { active.stop(); }
});
