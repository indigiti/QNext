import type { ScriptingEngine } from '@luxalgo/vela/plugin';

type Lane = 'pine' | 'qnext';
type Counter = { count: number; totalMs: number; maxMs: number };
const counter = (): Counter => ({ count: 0, totalMs: 0, maxMs: 0 });
const lane = () => ({ prepare: counter(), firstModel: counter(), modelDelivery: counter(), models: 0, sessions: 0 });
function record(c: Counter, ms: number): void {
  c.count++;
  c.totalMs += ms;
  c.maxMs = Math.max(c.maxMs, ms);
}

/** Opt-in, fixed-size local diagnostics. No source, symbols, models, timers,
 * network, storage, or individual samples are retained. First-model time
 * includes asynchronous worker delivery; it is not paint time or CPU time. */
export class IndicatorProfile {
  private readonly lanes = { pine: lane(), qnext: lane() };
  constructor(private readonly now: () => number = () => performance.now()) {}
  snapshot() { return JSON.parse(JSON.stringify(this.lanes)) as typeof this.lanes; }
  wrap(engine: ScriptingEngine, key: Lane): ScriptingEngine {
    const stats = this.lanes[key];
    return {
      language: engine.language,
      capabilities: engine.capabilities,
      prepare: async (source, id) => {
        const start = this.now();
        try { return await engine.prepare(source, id); }
        finally { record(stats.prepare, this.now() - start); }
      },
      execute: (req, handlers) => {
        const start = this.now();
        let first = true;
        stats.sessions++;
        return engine.execute(req, {
          ...handlers,
          onModel: (model) => {
            const at = this.now();
            if (first) {
              first = false;
              record(stats.firstModel, at - start);
            }
            stats.models++;
            try { handlers.onModel(model); }
            finally { record(stats.modelDelivery, this.now() - at); }
          },
        });
      },
    };
  }
}
