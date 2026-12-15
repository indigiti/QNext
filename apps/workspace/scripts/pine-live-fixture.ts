// Test-only entry: bundled into a separate temporary directory by Playwright.
import { PineWorkerEngine, PineEngine } from '@luxalgo/vela-pinets';
import type { ExecutionRequest, IndicatorModel, OHLCV } from '@luxalgo/vela/plugin';
import { withConfirmedMtfRecompute } from '../src/pine-engine';

const source = `//@version=6
// @qnext-incremental-mtf
indicator("QNext live worker parity", overlay=true)
htf = request.security(syminfo.tickerid, "5", close[1], lookahead=barmerge.lookahead_on)
plot(htf, "HTF")
plot(ta.ema(close, 3), "EMA")
`;
const plots = (model: IndicatorModel) => Object.fromEntries(model.series.flatMap(series =>
  'points' in series ? [[series.title, series.points.map(p => [p.time, p.value])]] : []));
const wait = async (ready: () => boolean) => {
  const end = performance.now() + 10000;
  while (!ready()) {
    if (performance.now() > end) throw Error('timed out waiting for model parity');
    await new Promise(resolve => setTimeout(resolve, 25));
  }
};
async function run() {
  const minute = 60000;
  const start = Math.floor(Date.now() / (5 * minute)) * 5 * minute - 60 * minute;
  const bar = (time: number, close: number, volume: number): OHLCV =>
    ({time, open: close-.1, high: close+.5, low: close-.5, close, volume});
  const bars = Array.from({length:60}, (_,i) => bar(start+i*minute,100+i/4,10));
  const higher = Array.from({length:17}, (_,i) => bar(start+(i-4)*5*minute,90+i,50));
  let reads = 0, history = 0, correction = 0;
  const listeners = new Set<() => void>();
  const fetchSeries: NonNullable<ExecutionRequest['fetchSeries']> = async (_symbol,_tf,range) => {
    reads++;
    return higher.filter(b => (range.from === undefined || b.time >= range.from) &&
      (range.to === undefined || b.time <= range.to)).map(b => ({...b}));
  };
  const worker = new PineWorkerEngine();
  const main = new PineEngine();
  const engine = withConfirmedMtfRecompute(worker, () => history, () => correction, {
    resolveKey: async (symbol,tf) => symbol+':'+tf,
    changedSince: () => true,
    subscribeCorrections: listener => { listeners.add(listener); return () => { listeners.delete(listener); }; },
  });
  const prepared = await engine.prepare(source, 'worker-live');
  const baseline = await main.prepare(source,'reference');
  const req: ExecutionRequest = {prepared, market:{symbol:'QNEXT:NIFTY-SYN+',timeframe:'1m'},
    bars, getBars:()=>bars, fetchSeries, mode:'live'};
  let latest: IndicatorModel | undefined;
  let deliveries = 0;
  const failures: Error[] = [];
  const session = engine.execute(req,{onModel:m=>{latest=m;deliveries++;},onError:e=>failures.push(e)});
  const checkpoints: string[] = [];
  async function compare(label: string) {
    let reference: IndicatorModel | undefined;
    const staticRun = main.execute({...req,prepared:baseline,mode:'static'},
      {onModel:m=>{reference=m;},onError:e=>failures.push(e)});
    try {
      await wait(()=>{if(failures.length) throw failures[0];return !!reference;});
      const expected = plots(reference!);
      if (!expected.HTF?.some(p=>typeof p[1]==='number' && Number.isFinite(p[1]))) throw Error('no HTF values');
      if (expected.EMA?.length !== bars.length) throw Error('incomplete EMA');
      await wait(()=>{if(failures.length) throw failures[0]; return !!latest && JSON.stringify(plots(latest))===JSON.stringify(expected);});
      checkpoints.push(label);
      return expected;
    } finally {staticRun.stop();}
  }
  try {
    await compare('initial');
    bars.at(-1)!.close += .25;
    session.notifyBars();
    await compare('forming-tail');
    bars.push(bar(start+60*minute,115.5,10));
    session.notifyBars();
    await compare('append');
    bars[5]!.close += .25;
    history++;
    session.notifyBars();
    const before = await compare('old-primary-correction');
    // No primary notify: the existing secondary correction subscription wakes
    // the SAME worker session and forces a complete reload of its HTF context.
    higher[6]!.close += .25;
    correction++;
    listeners.forEach(listener=>listener());
    const after = await compare('idle-secondary-correction');
    if (JSON.stringify(before.HTF)===JSON.stringify(after.HTF)) throw Error('secondary correction invisible');
    if (JSON.stringify(before.EMA)!==JSON.stringify(after.EMA)) throw Error('unexpected primary EMA change');
    if (reads < 2 || deliveries < 5) throw Error('missing real worker execution evidence');
    return {checkpoints, reads, deliveries};
  } finally {
    session.stop();
    worker.terminate();
    if (listeners.size) throw Error('correction listener leaked');
  }
}
run().then(result => { Object.assign(window,{__QNEXT_LIVE_FIXTURE__: {ok:true,...result}}); },
  error => { Object.assign(window,{__QNEXT_LIVE_FIXTURE__: {ok:false,error:String(error)}}); });
