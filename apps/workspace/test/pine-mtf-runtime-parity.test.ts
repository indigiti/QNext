import { expect, it, vi } from 'vitest';
import type { ExecutionRequest, IndicatorModel, OHLCV } from '@luxalgo/vela/plugin';
import { createQNextPineEngine, withConfirmedMtfRecompute } from '../src/pine-engine';

const SOURCE = `//@version=6
// @qnext-incremental-mtf
indicator("QNext confirmed HTF parity", overlay=true)
htf = request.security(syminfo.tickerid, "5", close[1], lookahead=barmerge.lookahead_on)
plot(htf, "HTF")
plot(ta.ema(close, 3), "EMA")
`;

// Execute the actual pinned in-process Pine runtime, not a mocked session.
// Worker transport and correction scheduling are covered independently.
function plots(model: IndicatorModel): Record<string, Array<[number, number | null]>> {
  return Object.fromEntries(model.series.flatMap(series =>
    'points' in series ? [[series.title, series.points.map(p=>[p.time, p.value] as [number, number | null])]] : []));
}

it('matches a fresh Pine MTF snapshot on initial execution, live tail, append, primary and secondary corrections', async () => {
  const minute = 60_000;
  const start = Math.floor(Date.now()/(5*minute))*5*minute - 60*minute;
  const bars: OHLCV[] = Array.from({length:60},(_,i)=>{
    const close = 100+i/4;
    return {time:start+i*minute,open:close-.1,high:close+.5,low:close-.5,close,volume:10};
  });
  const higher: OHLCV[] = Array.from({length:17},(_,i)=>{
    const close = 90+i;
    return {time:start+(i-4)*5*minute,open:close-.1,high:close+.5,low:close-.5,close,volume:50};
  });
  const gateway: NonNullable<ExecutionRequest['fetchSeries']> = async (_symbol,_tf,range)=>
    higher.filter(b=>(range.from===undefined || b.time>=range.from) && (range.to===undefined || b.time<=range.to))
      .map(b=>({...b}));
  const staticEngine = createQNextPineEngine('main');
  let correction = 0;
  const engine = withConfirmedMtfRecompute(createQNextPineEngine('main'), undefined, () => correction);
  const prepared = await engine.prepare(SOURCE, 'live-mtf-fixture');
  const baseline = await staticEngine.prepare(SOURCE,'static-mtf-fixture');
  const request: ExecutionRequest = {
    prepared,market:{symbol:'QNEXT:NIFTY-SYN+',timeframe:'1m'},bars,getBars:()=>bars,
    fetchSeries:gateway,mode:'live',
  };
  const models: IndicatorModel[] = [];
  const errors: Error[] = [];
  const active=engine.execute(request,{onModel:m=>models.push(m),onError:e=>errors.push(e)});
  async function reference() {
    let model: IndicatorModel | undefined;
    const failures: Error[] = [];
    const session=staticEngine.execute({...request,prepared:baseline,mode:'static'},{onModel:m=>{model=m;},onError:e=>failures.push(e)});
    try {
      await vi.waitFor(()=>{expect(failures).toHaveLength(0);expect(model).toBeDefined();},{timeout:10000,interval:25});
      return plots(model!);
    } finally {session.stop();}
  }
  try {
    const first=await reference();
    expect(first.HTF?.some((p)=>typeof p[1]==='number' && Number.isFinite(p[1]))).toBe(true);
    expect(first.EMA).toHaveLength(bars.length);
    await vi.waitFor(()=>{expect(errors).toHaveLength(0);expect(models.length).toBeGreaterThan(0);expect(plots(models.at(-1)!)).toEqual(first);},{timeout:10000,interval:25});
    // A forming-tail update and a new bar must produce the same plot values
    // as a fresh calculation without reopening the persistent session.
    bars.at(-1)!.close += .25;
    active.notifyBars();
    const tail=await reference();
    expect(tail.EMA).not.toEqual(first.EMA);
    await vi.waitFor(()=>{expect(errors).toHaveLength(0);expect(plots(models.at(-1)!)).toEqual(tail);},{timeout:10000,interval:25});
    bars.push({time:start+60*minute,open:115,high:116,low:114,close:115.5,volume:10});
    active.notifyBars();
    const appended=await reference();
    expect(appended.EMA).toHaveLength(bars.length);
    await vi.waitFor(()=>{expect(errors).toHaveLength(0);expect(plots(models.at(-1)!)).toEqual(appended);},{timeout:10000,interval:25});
    // The primary edit is outside the live tail: the wrapper must restart.
    bars[5]!.close += .25;
    active.notifyBars();
    const revised=await reference();
    expect(revised.EMA).not.toEqual(appended.EMA);
    await vi.waitFor(()=>{expect(errors).toHaveLength(0);expect(plots(models.at(-1)!)).toEqual(revised);},{timeout:10000,interval:25});
    // The chart OHLCV array stays unchanged: only the confirmed secondary
    // series is corrected. The public complete notification must refetch it.
    higher[6]!.close += .25;
    correction++;
    active.notifyBars();
    const secondaryRevised=await reference();
    expect(secondaryRevised.HTF).not.toEqual(revised.HTF);
    expect(secondaryRevised.EMA).toEqual(revised.EMA);
    await vi.waitFor(()=>{expect(errors).toHaveLength(0);expect(plots(models.at(-1)!)).toEqual(secondaryRevised);},{timeout:10000,interval:25});
  } finally {active.stop();}
},65000);
