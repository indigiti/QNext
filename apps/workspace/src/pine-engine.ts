import { PineEngine, PineWorkerEngine } from '@luxalgo/vela-pinets';
import type { ExecutionRequest, ExecutionSession, PreparedScript, ScriptingEngine } from '@luxalgo/vela/plugin';
import { BarRevisionIndex } from './bar-revision-index';
import { VELA_MAX_HISTORY } from './charts/history-pagination';
import type { VelaSignalTrace } from './charts/vela-signal-trace';
import { wrapPineModelTrace } from './charts/vela-pine-model-observer';

export type QNextPineMode = 'worker' | 'main';

export interface MtfCorrectionScope {
  resolveKey(symbol: string, timeframe: string): Promise<string>;
  changedSince(keys: ReadonlySet<string>, since: number): boolean;
  subscribeCorrections?(listener: () => void): () => void;
}

// Track the primary market and actual fetchSeries calls, not guessed Pine
// source strings. Keep a bounded union for dynamic inputs; unresolved or
// excessive dependencies deliberately retain the conservative global policy.
export function trackMtfCorrections(req: ExecutionRequest, scope: MtfCorrectionScope) {
  const keys = new Set<string>();
  const seen = new Map<string, Set<string>>();
  let seenCount = 0;
  let pending = 0;
  let unknown = false;
  const record = (symbol: string, timeframe: string) => {
    if (unknown) return;
    let frames = seen.get(symbol);
    if (frames?.has(timeframe)) return;
    if (seenCount >= 64) { unknown = true; return; }
    if (!frames) { frames = new Set<string>(); seen.set(symbol, frames); }
    frames.add(timeframe);
    seenCount++;
    pending++;
    void Promise.resolve().then(() => scope.resolveKey(symbol, timeframe)).then(
      key => { keys.add(key); },
      () => { unknown = true; },
    ).finally(() => { pending--; });
  };
  if (req.market.symbol && req.market.timeframe) record(req.market.symbol, req.market.timeframe);
  else unknown = true;
  const fetchSeries = req.fetchSeries;
  const request: ExecutionRequest = fetchSeries ? {...req, fetchSeries: (...args) => {
    record(args[0], args[1]);
    return fetchSeries(...args);
  }} : req;
  return {
    request,
    relevant: (since: number) => unknown || pending > 0 || keys.size === 0 || scope.changedSince(keys, since),
  };
}

// QNext uses the worker in production to keep Pine execution off the UI thread.
// Opt into 'main' in window.__QNEXT_CONFIG__ only for controlled parity diagnosis.
export function resolveQNextPineMode(value: unknown): QNextPineMode {
  return value === 'main' ? 'main' : 'worker';
}

export function createQNextPineEngine(mode: QNextPineMode = 'worker', trace?: VelaSignalTrace): ScriptingEngine {
  const engine = mode === 'main' ? new PineEngine() : new PineWorkerEngine();
  return trace ? wrapPineModelTrace(engine, trace) : engine;
}

/**
 * Fresh snapshots for explicitly opted-in MTF scripts and the installed Trinity
 * ribbon (legacy admin-managed copies predate the opt-in marker).
 * This is execution scheduling only: Pine's lookahead/offset semantics stay intact.
 */
export function withConfirmedMtfRecompute(
  engine: ScriptingEngine,
  historyRevision?: () => number,
  correctionRevision?: () => number,
  correctionScope?: MtfCorrectionScope,
): ScriptingEngine {
  const optedIn = new WeakSet<PreparedScript>();
  const incremental = new WeakSet<PreparedScript>();
  // Different revisions of the same indicator may prepare concurrently.
  // Key by both instance and exact source so a newer draft cannot evict an
  // older in-flight preparation and cause duplicate compilation.
  const preparing = new Map<string, Map<string, Promise<PreparedScript>>>();
  let pendingCount = 0;
  // A same-timestamp correction to the previous bar or a changed history
  // window must not be swallowed by the ordinary forming-bar tick dedupe.
  // O(1) per tick: do not hash or copy the full history in the UI thread.
  const snapshotKey = (req: ExecutionRequest, previous?: Array<number | undefined>): Array<number | undefined> => {
    const bars = req.getBars?.() ?? req.bars;
    const closed = bars[bars.length - 2];
    if (previous && previous[0] === bars.length &&
        Object.is(previous[1], bars[0]?.time) &&
        Object.is(previous[2], bars[bars.length - 1]?.time) &&
        Object.is(previous[3], closed?.time) &&
        Object.is(previous[4], closed?.open) &&
        Object.is(previous[5], closed?.high) &&
        Object.is(previous[6], closed?.low) &&
        Object.is(previous[7], closed?.close) &&
        Object.is(previous[8], closed?.volume)) return previous;
    return [
      bars.length, bars[0]?.time, bars[bars.length - 1]?.time,
      closed?.time, closed?.open, closed?.high, closed?.low, closed?.close, closed?.volume,
    ];
  };

  return {
    language: engine.language,
    capabilities: engine.capabilities,
    prepare(source, id) {
      const pending = preparing.get(id)?.get(source);
      if (pending) return pending;
      const promise = Promise.resolve().then(async () => {
        const prepared = await engine.prepare(source, id);
        const explicit = /^[ \t]*\/\/[ \t]*@qnext-confirmed-mtf-recompute[ \t]*\r?$/m.test(source);
        const legacyTrinity = prepared.meta.title?.trim().toLowerCase() === 'trinity midpoint atr ribbon'
          && /\brequest\s*\.\s*security\s*\(/.test(source);
        const streaming = /^[ \t]*\/\/[ \t]*@qnext-incremental-mtf[ \t]*\r?$/m.test(source);
        // The confirmed snapshot marker wins if both policies are present.
        // Explicit streaming is a separate staging policy, never implicit.
        if (streaming && !explicit && engine.capabilities.streaming && !prepared.reactsToViewport) {
          incremental.add(prepared);
        } else if (explicit || legacyTrinity) {
          optedIn.add(prepared);
        }
        return prepared;
      });
      // Bound retained source references and clear success/failure alike.
      if (pendingCount < 16) {
        const versions = preparing.get(id) ?? new Map<string, Promise<PreparedScript>>();
        preparing.set(id, versions);
        versions.set(source, promise);
        pendingCount++;
        const clear = () => {
          if (versions.get(source) !== promise) return;
          versions.delete(source);
          pendingCount--;
          if (versions.size === 0) preparing.delete(id);
        };
        void promise.then(clear, clear);
      }
      return promise;
    },
    execute(req, handlers) {
      const streaming = req.mode === 'live' && incremental.has(req.prepared) && !req.prepared.reactsToViewport;
      if (!streaming && (req.mode !== 'live' || !optedIn.has(req.prepared))) {
        return engine.execute(req, handlers);
      }
      const tracked = correctionScope && req.fetchSeries ? trackMtfCorrections(req, correctionScope) : undefined;
      req = tracked?.request ?? req;
      if (streaming) {
        return wakeOnMtfCorrection(revisionSafeLiveSession(req, engine.execute(req, handlers), correctionRevision, tracked?.relevant, historyRevision),
          correctionRevision, tracked?.relevant, correctionScope?.subscribeCorrections);
      }
      // Rebuild from the latest candle snapshot rather than mutating a cached
      // secondary Pine context. Input changes still trigger a run immediately.
      const session = engine.execute({ ...req, mode: 'static' }, handlers);
      let lastScheduled = snapshotKey(req);
      const closedIndex = new BarRevisionIndex(VELA_MAX_HISTORY, true);
      let observedRevision = historyRevision?.();
      // Separate actual live correction hints from ordinary history reads:
      // the engine's own fetchSeries calls must not invalidate its snapshot.
      const readCorrection = req.fetchSeries ? correctionRevision : undefined;
      let observedCorrection = readCorrection?.();
      const compareClosed = (fenced = false): boolean => {
        const bars = req.getBars?.() ?? req.bars;
        const count = Math.max(0, bars.length - 1);
        // With the provider revision fence unchanged, normal rollover
        // needs only the previous closed tail and newly closed candle.
        // Completion, backfill and corrections still scan exactly.
        const prefix = fenced
          ? closedIndex.fencedTailPrefix(bars, count)
          : closedIndex.prefix(bars, count);
        const changed = prefix !== count || closedIndex.length !== count;
        closedIndex.capture(bars, prefix, count);
        observedRevision = historyRevision?.();
        return changed;
      };
      compareClosed();
      let lastComplete: Array<number | undefined> | undefined;
      let lastCompleteSnapshot: Array<number | undefined> | undefined;
      let stopped = false;
      const active: ExecutionSession = {
        ...session,
        update(inputs, props) {
          if (stopped) return;
          // A new input revision invalidates completion dedupe, even
          // if the price snapshot has not changed.
          lastComplete = lastCompleteSnapshot = undefined;
          if (props === undefined) session.update(inputs);
          else session.update(inputs, props);
        },
        stop() {
          if (stopped) return;
          stopped = true;
          closedIndex.clear();
          session.stop();
        },
        notifyBars(reason) {
          if (stopped) return;
          if (reason === 'backfill') {
            compareClosed();
            observedCorrection = readCorrection?.();
            lastScheduled = snapshotKey(req, lastScheduled);
            lastComplete = lastCompleteSnapshot = undefined;
            session.notifyBars(reason);
            return;
          }
          const current = snapshotKey(req, lastScheduled);
          const correction = readCorrection?.();
          const secondaryChanged = correction !== observedCorrection &&
            (observedCorrection === undefined || !tracked || tracked.relevant(observedCorrection));
          observedCorrection = correction;
          // Exact validation on boundaries, backfills and provider corrections.
          // Without provider revision evidence, use the conservative full scan.
          const revisionHintChanged = historyRevision ? historyRevision() !== observedRevision : true;
          const verify = reason === 'complete' || current !== lastScheduled || revisionHintChanged || secondaryChanged;
          const closedChanged = verify && compareClosed(
            reason === undefined && historyRevision !== undefined &&
            !revisionHintChanged && !secondaryChanged,
          );
          if (reason === 'complete') {
            // Repeated final notifications must not launch another full MTF
            // rebuild. Include the final bar payload, not just its timestamp.
            const bars = req.getBars?.() ?? req.bars;
            const last = bars[bars.length - 1];
            const final = [last?.time, last?.open, last?.high, last?.low, last?.close, last?.volume];
            if (!secondaryChanged && !closedChanged && current === lastCompleteSnapshot && lastComplete?.every((value, i) => Object.is(value, final[i]))) return;
            lastComplete = final;
            lastCompleteSnapshot = current;
          } else {
            // Before a new forming bar arrives, the last candle can itself
            // be a previously confirmed final. A same-timestamp correction
            // to it must not disappear into the forming-tick suppression.
            let revisedFinal = false;
            if (revisionHintChanged && lastComplete && Object.is(current[2], lastComplete[0])) {
              const bars = req.getBars?.() ?? req.bars;
              const last = bars[bars.length - 1];
              if (last && (!Object.is(lastComplete[1], last.open) ||
                  !Object.is(lastComplete[2], last.high) ||
                  !Object.is(lastComplete[3], last.low) ||
                  !Object.is(lastComplete[4], last.close) ||
                  !Object.is(lastComplete[5], last.volume))) {
                revisedFinal = true;
                lastComplete = [last.time, last.open, last.high, last.low, last.close, last.volume];
                // Keep an explicit completion notification meaningful.
                lastCompleteSnapshot = undefined;
              }
            }
            if (current === lastScheduled && !closedChanged && !revisedFinal && !secondaryChanged) return;
            if ((closedChanged && !revisedFinal) || secondaryChanged) lastComplete = lastCompleteSnapshot = undefined;
          }
          lastScheduled = current;
          session.notifyBars(secondaryChanged ? 'complete' : reason);
        },
      };
      return wakeOnMtfCorrection(active, correctionRevision, tracked?.relevant, correctionScope?.subscribeCorrections);
    },
  };
}

// A correction to an already subscribed secondary series must wake an idle
// primary session. Defer until the provider's synchronous chart callback
// completes, and avoid a duplicate rerun if that callback already notified us.
export function wakeOnMtfCorrection(session: ExecutionSession,
  read?: () => number, relevant?: (since: number) => boolean,
  subscribe?: (listener: () => void) => () => void,
): ExecutionSession {
  if (!read || !relevant || !subscribe) return session;
  let observed = read();
  let queued = false;
  let stopped = false;
  const notify = (reason?: Parameters<ExecutionSession['notifyBars']>[0]) => {
    if (stopped) return;
    observed = read();
    session.notifyBars(reason);
  };
  const off = subscribe(() => {
    if (queued || stopped) return;
    queued = true;
    queueMicrotask(() => {
      queued = false;
      if (stopped) return;
      if (read() !== observed && relevant(observed)) notify('complete');
      else observed = read();
    });
  });
  return {...session, notifyBars: notify, stop() {
    if (stopped) return;
    stopped = true;
    off();
    session.stop();
  }};
}

/**
 * Opt-in persistent MTF execution using the pinned public streaming port.
 * The worker sends only bars at/after its previously shipped tail. Older
 * edits, truncation and a backfill require a full restart via 'complete'.
 * Compare exact mutable OHLCV snapshots; do not infer correction safety
 * from a provider hint alone. Existing confirmed-only scripts stay static.
 */
function revisionSafeLiveSession(
  req: ExecutionRequest,
  session: ExecutionSession,
  correctionRevision?: () => number,
  relevantCorrection?: (since: number) => boolean,
  historyRevision?: () => number,
): ExecutionSession {
  const revisions = new BarRevisionIndex(VELA_MAX_HISTORY, true);
  const barsNow = () => req.getBars?.() ?? req.bars;
  const initial = barsNow();
  revisions.capture(initial);
  let lastTime = initial.at(-1)?.time;
  let firstTime = initial[0]?.time;
  let observedHistory = historyRevision?.();
  const readCorrection = req.fetchSeries ? correctionRevision : undefined;
  let observedCorrection = readCorrection?.();
  let pendingBackfill = req.historyState === 'backfill';
  let stopped = false;
  return {
    ...session,
    stop() {
      if (stopped) return;
      stopped = true;
      revisions.clear();
      session.stop();
    },
    update(inputs, props) {
      if (stopped) return;
      if (props === undefined) session.update(inputs);
      else session.update(inputs, props);
    },
    setVisibleRange(range) {
      if (!stopped) session.setVisibleRange(range);
    },
    notifyBars(reason) {
      if (stopped) return;
      if (reason === 'backfill') {
        pendingBackfill = true;
        return;
      }
      if (pendingBackfill && reason !== 'complete') return;
      const bars = barsNow();
      const oldCount = revisions.length;
      const currentHistory = historyRevision?.();
      // Production provider increments historyRevision before late/corrected
      // updates and REST history merges. Ordinary forming ticks in an unchanged
      // window need only exact tail comparison. Boundary/completion notifications
      // and callers without that contract retain the full exact scan.
      const tailOnly = historyRevision !== undefined && currentHistory === observedHistory &&
        !pendingBackfill && reason === undefined && oldCount > 0 &&
        (bars.length === oldCount || bars.length === oldCount + 1) &&
        Object.is(firstTime, bars[0]?.time) && Object.is(lastTime, bars[oldCount - 1]?.time);
      const prefix = tailOnly ? revisions.fencedTailPrefix(bars) : revisions.prefix(bars);
      observedHistory = currentHistory;
      const changed = prefix !== bars.length || oldCount !== bars.length;
      const correction = readCorrection?.();
      const secondaryChanged = correction !== observedCorrection &&
        (observedCorrection === undefined || !relevantCorrection || relevantCorrection(observedCorrection));
      observedCorrection = correction;
      // A bounded index overflow cannot prove tail-only changes.
      // A secondary series may have changed without changing any primary bar.
      // The public port cannot safely patch that cached Pine context in place.
      const restart = pendingBackfill || secondaryChanged || bars.length > VELA_MAX_HISTORY ||
        (changed && (oldCount === 0 || bars.length < oldCount || prefix < oldCount - 1 ||
          !Object.is(bars[oldCount - 1]?.time, lastTime)));
      if (!changed && !restart) return;
      revisions.capture(bars, prefix);
      lastTime = bars.at(-1)?.time;
      firstTime = bars[0]?.time;
      pendingBackfill = false;
      session.notifyBars(restart ? 'complete' : undefined);
    },
  };
}
