import { describe, expect, it, vi } from 'vitest';
import type {
  ExecutionRequest, ExecutionSession, PreparedScript, ScriptingEngine,
} from '@luxalgo/vela/plugin';
import { trackMtfCorrections, wakeOnMtfCorrection, withConfirmedMtfRecompute } from '../src/pine-engine';

function setup(title = 'FVG', historyRevision?: () => number, correctionRevision?: () => number) {
  const session: ExecutionSession = {
    getContext: vi.fn(async () => null),
    update: vi.fn(),
    setVisibleRange: vi.fn(),
    notifyBars: vi.fn(),
    stop: vi.fn(),
  };
  const execute = vi.fn((_req: ExecutionRequest) => session);
  const prepare = async (): Promise<PreparedScript> => ({
    language: 'pine', inputs: [], meta: { title, overlay: true },
    reactsToViewport: false, token: null,
  });
  const upstream: ScriptingEngine = {
    language: 'pine',
    capabilities: { streaming: true, inputs: true, visibleRange: true },
    prepare, execute,
  };
  const engine = withConfirmedMtfRecompute(upstream, historyRevision, correctionRevision);
  const bars: ExecutionRequest['bars'] = [
    { time: 15_000, open: 1, high: 1, low: 1, close: 1 },
  ];
  const request = (prepared: PreparedScript): ExecutionRequest => ({
    prepared, mode: 'live', market: { symbol: 'NIFTY-SYN+', timeframe: '15s' },
    bars, getBars: () => bars, inputs: { gapTf: '2' },
  });
  return { engine, execute, session, bars, request, handlers: { onModel: vi.fn() } };
}

describe('confirmed MTF snapshot policy', () => {
  it('keeps the selected timeframe and reruns on inputs or a new chart bar, not every tick', async () => {
    const { engine, execute, session, bars, request, handlers } = setup();
    const prepared = await engine.prepare('//@version=6\n// @qnext-confirmed-mtf-recompute', 'fvg');
    const active = engine.execute(request(prepared), handlers);
    expect(execute.mock.calls[0]?.[0]).toMatchObject({ mode: 'static', inputs: { gapTf: '2' } });
    active.update({ gapTf: '5' });
    expect(session.update).toHaveBeenCalledWith({ gapTf: '5' });
    active.notifyBars();
    expect(session.notifyBars).not.toHaveBeenCalled();
    bars.push({ ...bars[0]!, time: 30_000 });
    active.notifyBars();
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(1);
    active.notifyBars('backfill');
    active.notifyBars('complete');
    expect(session.notifyBars).toHaveBeenCalledWith('backfill');
    expect(session.notifyBars).toHaveBeenCalledWith('complete');
    active.stop();
    expect(session.stop).toHaveBeenCalledOnce();
  });

  it('automatically uses snapshots for the legacy Trinity ribbon without changing its inputs', async () => {
    const { engine, execute, session, bars, request, handlers } = setup('Trinity MidPoint ATR Ribbon');
    const prepared = await engine.prepare('//@version=6\nplot(request.security(syminfo.tickerid, "1", close))', 'trinity');
    const req = { ...request(prepared), inputs: { higherTf: '1' } };
    const active = engine.execute(req, handlers);
    expect(execute.mock.calls[0]?.[0]).toMatchObject({ mode: 'static', inputs: { higherTf: '1' } });
    active.update({ higherTf: '2' });
    active.update({ higherTf: '5' });
    expect(session.update).toHaveBeenLastCalledWith({ higherTf: '5' });
    bars[0] = { ...bars[0]!, close: 2 };
    active.notifyBars();
    expect(session.notifyBars).not.toHaveBeenCalled();
    bars.push({ ...bars[0]!, time: 30_000 });
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(1);
    // A late revision of the previous bar must invalidate the snapshot.
    bars[0] = { ...bars[0]!, high: 3 };
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(2);
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(2);
    active.notifyBars('complete');
    expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
    active.stop();
  });

  it('does not switch other MTF indicators or a Trinity title without security calls', async () => {
    for (const [title, source] of [
      ['Other MTF', 'plot(request.security(syminfo.tickerid, "1", close))'],
      ['Trinity MidPoint ATR Ribbon', 'plot(close)'],
    ] as const) {
      const { engine, execute, request, handlers } = setup(title);
      const prepared = await engine.prepare(source, 'unrelated');
      const req = request(prepared);
      engine.execute(req, handlers);
      expect(execute.mock.calls[0]?.[0]).toBe(req);
    }
  });

  it('leaves unrelated live scripts streaming', async () => {
    const { engine, execute, session, request, handlers } = setup();
    const prepared = await engine.prepare('//@version=6', 'ema');
    const req = request(prepared);
    expect(engine.execute(req, handlers)).toBe(session);
    expect(execute.mock.calls[0]?.[0]).toBe(req);
  });
});


it('joins the backfill snapshot and preserves subsequent closed-bar revisions', async () => {
  const {engine, session, bars, request, handlers} = setup();
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute', 'backfill');
  const active = engine.execute(request(prepared), handlers);
  bars.unshift({...bars[0]!, time: 0});
  active.notifyBars('backfill');
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  bars[0]!.volume = 7;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(3);
  active.stop();
});

it('coalesces identical completed snapshots but retains final corrections and explicit backfill', async () => {
  const { engine, session, bars, request, handlers } = setup();
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute', 'complete');
  const active = engine.execute(request(prepared), handlers);
  active.notifyBars('complete');
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  bars[0] = { ...bars[0]!, close: 2, high: 2 };
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.notifyBars('backfill');
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(4);
  active.stop();
});

it('retains completion after input revision on the same bar', async () => {
  const { engine, session, request, handlers } = setup();
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute', 'inputs');
  const active = engine.execute(request(prepared), handlers);
  active.notifyBars('complete');
  active.update({ gapTf: '5' });
  active.notifyBars('complete');
  expect(session.update).toHaveBeenCalledWith({ gapTf: '5' });
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.stop();
});

it('detects an old closed-bar correction even when the final two candles are unchanged', async () => {
  const {engine, session, bars, request, handlers} = setup();
  bars.push(...[30_000, 45_000, 60_000].map(time => ({...bars[0]!, time})));
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute', 'old-correction');
  const active = engine.execute(request(prepared), handlers);
  active.notifyBars('complete');
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  bars[0]!.close = 2;
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.stop();
});

it('checks actual historical corrections on provider revision hints without rebuilding on ordinary forming ticks', async () => {
  let revision = 0;
  const {engine, session, bars, request, handlers} = setup('FVG', () => revision);
  bars.push(...[30_000, 45_000, 60_000].map(time => ({...bars[0]!, time})));
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute', 'provider-correction');
  const active = engine.execute(request(prepared), handlers);
  bars[3]!.close = 2;
  active.notifyBars();
  expect(session.notifyBars).not.toHaveBeenCalled();
  revision++;
  active.notifyBars(); // hint without a closed correction
  expect(session.notifyBars).not.toHaveBeenCalled();
  bars[0]!.volume = 9;
  revision++;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  active.stop();
});

it('recomputes a revised confirmed latest bar even before the next forming bar arrives', async () => {
  let revision = 0;
  const {engine, session, bars, request, handlers} = setup('FVG', () => revision);
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute', 'latest-final');
  const active = engine.execute(request(prepared), handlers);
  active.notifyBars('complete');
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  bars[0]!.volume = 11;
  revision++;
  active.notifyBars();
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.notifyBars('complete');
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(3);
  bars.push({...bars[0]!, time:30_000});
  active.notifyBars();
  bars[1]!.close = 2;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(4);
  active.stop();
  active.stop();
  active.notifyBars('complete');
  active.update({gapTf:'5'});
  expect(session.stop).toHaveBeenCalledOnce();
  expect(session.notifyBars).toHaveBeenCalledTimes(4);
  expect(session.update).not.toHaveBeenCalled();
});

it('opts into streaming MTF only explicitly and restarts for older corrections or backfills', async () => {
  const {engine,execute,session,bars,request,handlers}=setup('Trinity MidPoint ATR Ribbon');
  bars.push(...[30_000,45_000,60_000].map(time=>({...bars[0]!,time})));
  const p=await engine.prepare('// @qnext-incremental-mtf\nplot(request.security(syminfo.tickerid,"1",close))','mtf-live');
  const req=request(p);
  const active=engine.execute(req,handlers);
  expect(execute.mock.calls[0]![0]).toBe(req);
  active.notifyBars();
  expect(session.notifyBars).not.toHaveBeenCalled();
  bars.at(-1)!.close=2;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenLastCalledWith(undefined);
  bars.push({...bars.at(-1)!,time:75_000});
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenLastCalledWith(undefined);
  bars[0]!.volume=3;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
  bars.at(-1)!.time=76_000;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
  const before=vi.mocked(session.notifyBars).mock.calls.length;
  bars.unshift({...bars[0]!,time:0});
  active.notifyBars('backfill');
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(before);
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(before+1);
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledTimes(before+1);
  active.update({gapTf:'5'},{pyramiding:3});
  expect(session.update).toHaveBeenLastCalledWith({gapTf:'5'},{pyramiding:3});
  active.stop();
  active.stop();
  active.notifyBars('complete');
  expect(session.stop).toHaveBeenCalledOnce();
  expect(session.notifyBars).toHaveBeenCalledTimes(before+1);
});

it('retains confirmed-only mode when markers conflict and forwards declaration props', async () => {
  const {engine,execute,session,request,handlers}=setup();
  const p=await engine.prepare('// @qnext-incremental-mtf\n// @qnext-confirmed-mtf-recompute','conflict');
  const active=engine.execute(request(p),handlers);
  expect(execute.mock.calls[0]![0].mode).toBe('static');
  active.update({gapTf:'5'},{pyramiding:3});
  expect(session.update).toHaveBeenLastCalledWith({gapTf:'5'},{pyramiding:3});
  active.stop();
});

it('releases deferred incremental history only on completion', async () => {
  const {engine,session,request,handlers,bars}=setup();
  const p=await engine.prepare('// @qnext-incremental-mtf','deferred-stream');
  const active=engine.execute({...request(p),historyState:'backfill'},handlers);
  bars.push({...bars[0]!,time:30_000});
  active.notifyBars();
  expect(session.notifyBars).not.toHaveBeenCalled();
  active.notifyBars('complete');
  expect(session.notifyBars).toHaveBeenCalledOnce();
  expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
  active.stop();
});


it.each(['@qnext-confirmed-mtf-recompute','@qnext-incremental-mtf'])(
  'refreshes unchanged primary snapshots on independent correction hints for %s',
  async marker => {
    let history = 0, correction = 0;
    const {engine,session,request,handlers} = setup('FVG', () => history, () => correction);
    const prepared = await engine.prepare('// '+marker, 'secondary-revision');
    const active = engine.execute({...request(prepared),fetchSeries:async()=>[]},handlers);
    try {
      active.notifyBars('complete');
      const before = vi.mocked(session.notifyBars).mock.calls.length;
      history++;
      active.notifyBars();
      expect(session.notifyBars).toHaveBeenCalledTimes(before);
      correction++;
      active.notifyBars('complete');
      expect(session.notifyBars).toHaveBeenCalledTimes(before+1);
      expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
      active.notifyBars('complete');
      expect(session.notifyBars).toHaveBeenCalledTimes(before+1);
      correction++;
      active.notifyBars();
      expect(session.notifyBars).toHaveBeenCalledTimes(before+2);
      expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
      active.notifyBars();
      expect(session.notifyBars).toHaveBeenCalledTimes(before+2);
    } finally {active.stop();}
  },
);


it('tracks actual secondary fetch dependencies and stays conservative during identity resolution', async () => {
  const {engine,request} = setup();
  const prepared = await engine.prepare('// @qnext-incremental-mtf','dependency-scope');
  const epochs = new Map<string,number>();
  const changedSince = vi.fn((keys:ReadonlySet<string>, since:number) =>
    [...keys].some(key => (epochs.get(key) ?? 0) > since));
  const tracker = trackMtfCorrections({...request(prepared),fetchSeries:async()=>[]},{
    resolveKey:async(symbol,tf)=>symbol+':'+tf,
    changedSince,
  });
  expect(tracker.relevant(0)).toBe(true);
  await vi.waitFor(()=>expect(tracker.relevant(0)).toBe(false));
  epochs.set('OTHER:5',1);
  expect(tracker.relevant(0)).toBe(false);
  await tracker.request.fetchSeries!('HTF','5',{});
  await vi.waitFor(()=>expect(tracker.relevant(0)).toBe(false));
  epochs.set('HTF:5',2);
  expect(tracker.relevant(1)).toBe(true);
  expect(tracker.relevant(2)).toBe(false);
  epochs.set('NIFTY-SYN+:15s',3);
  expect(tracker.relevant(2)).toBe(true);
});

it('falls back to global invalidation when a dependency cannot be resolved', async () => {
  const {engine,request} = setup();
  const prepared = await engine.prepare('// @qnext-incremental-mtf','unknown-dependency');
  const tracker = trackMtfCorrections({...request(prepared),fetchSeries:async()=>[]},{
    resolveKey:async()=>{throw Error('not registered');},
    changedSince:()=>false,
  });
  await tracker.request.fetchSeries!('unknown','5',{});
  await Promise.resolve();
  expect(tracker.relevant(0)).toBe(true);
});


it('uses fenced tail updates and rechecks the full index on provider revision', async () => {
  let revision = 0;
  const {engine, session, bars, request, handlers} = setup('MTF', () => revision);
  bars.push(...[30_000,45_000,60_000].map(time=>({...bars[0]!,time})));
  const prepared = await engine.prepare('// @qnext-incremental-mtf','fenced-tail');
  const active = engine.execute(request(prepared),handlers);
  bars.at(-1)!.close = 2;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenLastCalledWith(undefined);
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  bars[0]!.volume = 9;
  revision++;
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
  active.notifyBars();
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  active.stop();
});


it('wakes idle secondary corrections once and disposes the listener', async () => {
  const {session} = setup();
  let epoch = 0, relevant = true;
  const listeners = new Set<() => void>();
  const active = wakeOnMtfCorrection(session, () => epoch, () => relevant, listener => {
    listeners.add(listener);
    return () => { listeners.delete(listener); };
  });
  const correction = () => { epoch++; listeners.forEach(f => f()); };
  correction(); correction();
  await Promise.resolve();
  expect(session.notifyBars).toHaveBeenCalledTimes(1);
  expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
  correction();
  active.notifyBars();
  await Promise.resolve();
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  relevant = false;
  correction();
  await Promise.resolve();
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  relevant = true;
  correction();
  active.stop();
  await Promise.resolve();
  expect(session.notifyBars).toHaveBeenCalledTimes(2);
  expect(listeners.size).toBe(0);
  expect(session.stop).toHaveBeenCalledOnce();
});

it('streams a fenced append including the revised previous tail and restarts for older edits', async () => {
  let revision = 0;
  const {engine,session,request,handlers,bars} = setup('MTF', () => revision);
  bars.push(...[30_000,45_000,60_000].map(time=>({...bars[0]!,time})));
  const p = await engine.prepare('// @qnext-incremental-mtf','fenced-append');
  const active = engine.execute(request(p),handlers);
  try {
    bars.at(-1)!.close = 9;
    bars.push({...bars.at(-1)!,time:75_000});
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledOnce();
    expect(session.notifyBars).toHaveBeenLastCalledWith(undefined);
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(1);
    bars[0]!.volume = 9;
    revision++;
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(2);
    expect(session.notifyBars).toHaveBeenLastCalledWith('complete');
  } finally { active.stop(); }
});

it('avoids scanning the confirmed MTF historical prefix on fenced rollover but checks revisions and completions', async () => {
  let revision = 0;
  const {engine,session,bars,request,handlers} = setup('MTF', () => revision);
  bars.push(...Array.from({length:99}, (_,i)=>({...bars[0]!,time:(i+2)*15_000})));
  let reads = 0;
  let firstClose = 1;
  Object.defineProperty(bars[0]!, 'close', {
    configurable: true, enumerable: true,
    get: () => { reads++; return firstClose; },
  });
  const prepared = await engine.prepare('// @qnext-confirmed-mtf-recompute','confirmed-fenced-rollover');
  const active = engine.execute(request(prepared),handlers);
  try {
    reads = 0;
    bars.push({...bars.at(-1)!,time:101*15_000});
    active.notifyBars();
    expect(session.notifyBars).toHaveBeenCalledTimes(1);
    expect(reads).toBe(0);
    firstClose = 4;
    revision++;
    active.notifyBars();
    expect(reads).toBeGreaterThan(0);
    expect(session.notifyBars).toHaveBeenCalledTimes(2);
    reads = 0;
    active.notifyBars('complete');
    expect(reads).toBeGreaterThan(0);
    expect(session.notifyBars).toHaveBeenCalledTimes(3);
  } finally {active.stop();}
});

it('deduplicates exact MTF fetch dependencies without conflating symbol and timeframe pairs', async () => {
  const {engine,request} = setup();
  const prepared = await engine.prepare('// @qnext-incremental-mtf','pair-cache');
  const resolveKey = vi.fn(async (symbol:string, tf:string) => JSON.stringify([symbol,tf]));
  const tracker = trackMtfCorrections({...request(prepared),fetchSeries:async()=>[]},{
    resolveKey, changedSince:()=>false,
  });
  await Promise.all(Array.from({length:100},()=>tracker.request.fetchSeries!('A:B','C',{})));
  await tracker.request.fetchSeries!('A','B:C',{});
  await vi.waitFor(()=>expect(tracker.relevant(0)).toBe(false));
  expect(resolveKey).toHaveBeenCalledTimes(3);
});
