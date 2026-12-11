import type { VelaWorkspace } from '@luxalgo/vela/workspace';
import { nextVelaHistoryDepth, VELA_INITIAL_HISTORY, VELA_MAX_HISTORY } from './history-pagination';

// Vela 0.10.14 owns live updates, hidden-tab gap healing, and viewport policy.
// Extend older history only after a leftward pan, using depth-only setMarket.
// Never set visibleRange on a routine refresh: its data-bounded timestamps
// cannot preserve empty right margins or exact zoom.
export function shouldFetchOlderVela(
  range: { from: number; to: number },
  previousFrom: number | undefined,
  oldest: number | null,
): boolean {
  if (oldest === null || previousFrom === undefined) return false;
  if (!Number.isFinite(range.from) || !Number.isFinite(range.to)) return false;
  const width = range.to - range.from;
  if (width <= 0 || range.from >= previousFrom - 1) return false;
  return range.from <= oldest + width * 0.65;
}

export function installVelaPanHistory(workspace: VelaWorkspace): () => void {
  const attachments = new Map<object, Array<() => void>>();
  const timers = new Map<object, ReturnType<typeof setTimeout>>();
  function synchronize(): void {
    const liveCharts = new Set(workspace.cells().map((cell) => cell.chart));
    for (const [chart, unbind] of attachments) {
      if (liveCharts.has(chart as typeof workspace.chart)) continue;
      unbind.forEach((dispose) => dispose());
      const timer = timers.get(chart);
      if (timer) clearTimeout(timer);
      timers.delete(chart);
      attachments.delete(chart);
    }

    for (const cell of workspace.cells()) {
      const chart = cell.chart;
      if (attachments.has(chart)) continue;

      // The initial history:complete may predate attachment, and a market switch
      // emits market:changed after its first paint. Recover the real loaded edge
      // from Vela's public replay bounds (not the viewport's blank margin).
      const loadedEdge = (): number | null => {
        const first = chart.replay?.bounds?.first;
        return typeof first === 'number' && Number.isFinite(first) && first > 0 ? first : null;
      };
      let oldest: number | null = loadedEdge();
      let lastFrom: number | undefined = chart.getVisibleRange?.()?.from;
      let depth = chart.market.bars ?? VELA_INITIAL_HISTORY;
      let lastLoaded = 0;
      let beforeLoad = 0;
      let inFlight = false;
      let retryAt = 0;
      let generation = 0;
      let disposed = false;
      let pendingRange: { from: number; to: number } | undefined;
      const marketKey = () => JSON.stringify([chart.market.symbol, chart.market.timeframe]);
      let identity = marketKey();
      const cancelTimer = () => {
        const timer = timers.get(chart);
        if (timer) clearTimeout(timer);
        timers.delete(chart);
      };
      const deferRetry = (delay: number) => {
        retryAt = Date.now() + delay;
        inFlight = false;
      };

      const disposers = [
        chart.on('history:complete', (event) => {
          if (identity !== marketKey()) return;
          const previousOldest = oldest;
          oldest = Number.isFinite(event.oldestTime) && event.oldestTime > 0
            ? event.oldestTime : loadedEdge();
          const progressed = event.barsLoaded > beforeLoad ||
            (oldest !== null && previousOldest !== null && oldest < previousOldest);
          if (event.reason === 'aborted') deferRetry(5_000);
          else if (event.reason === 'genesis' || (inFlight && !progressed)) deferRetry(30_000);
          else { retryAt = 0; inFlight = false; }
          lastLoaded = event.barsLoaded;
        }),
        chart.on('market:changed', () => {
          generation++;
          identity = marketKey();
          oldest = loadedEdge();
          lastFrom = chart.getVisibleRange?.()?.from;
          depth = chart.market.bars ?? VELA_INITIAL_HISTORY;
          lastLoaded = 0;
          beforeLoad = 0;
          inFlight = false;
          retryAt = 0;
          pendingRange = undefined;
          cancelTimer();
        }),
        chart.on('viewport:changed', (range) => {
          const previous = lastFrom;
          lastFrom = range.from;
          oldest = loadedEdge() ?? oldest;
          pendingRange = range;
          if (disposed || identity !== marketKey() || inFlight || Date.now() < retryAt ||
              chart.replay?.state?.active || !shouldFetchOlderVela(range, previous, oldest)) return;
          // Coalesce rather than restarting the timer on every pointer movement.
          // A continuous drag must not starve the history request.
          if (timers.has(chart)) return;
          const requestedGeneration = generation;
          timers.set(chart, setTimeout(() => {
            timers.delete(chart);
            if (disposed || requestedGeneration !== generation || identity !== marketKey() ||
                inFlight || Date.now() < retryAt || chart.replay?.state?.active) return;
            const current = pendingRange;
            const edge = loadedEdge() ?? oldest;
            if (!current || edge === null || current.from > edge + (current.to - current.from) * 0.65) return;
            const requested = Math.max(depth, chart.market.bars ?? VELA_INITIAL_HISTORY);
            // A same-depth setMarket is a no-op in Vela. Each attempt must
            // request a distinct depth, even after a recoverable error.
            const target = nextVelaHistoryDepth(requested);
            if (target <= requested || target > VELA_MAX_HISTORY) return;
            beforeLoad = lastLoaded;
            depth = target;
            inFlight = true;
            // The native extension preserves the viewport and deduplicates
            // the previous boundary; never pass a sampled visibleRange.
            void chart.setMarket({ bars: target }).then(async () => {
              // setMarket resolves at first paint; completion is per-load.
              await chart.historyComplete?.();
              if (disposed || requestedGeneration !== generation || identity !== marketKey()) return;
              if (inFlight) deferRetry(5_000);
            }).catch((error) => {
              if (disposed || requestedGeneration !== generation || identity !== marketKey()) return;
              deferRetry(5_000);
              console.warn('QNext Vela historical pan load failed', error);
            });
          }, 140));
        }),
      ];
      attachments.set(chart, [...disposers, () => { disposed = true; generation++; cancelTimer(); }]);
    }
  }

  synchronize();
  const created = workspace.on('cell:created', synchronize);
  const destroyed = workspace.on('cell:destroyed', synchronize);
  return () => {
    created();
    destroyed();
    for (const unbind of attachments.values()) unbind.forEach((fn) => fn());
    for (const timer of timers.values()) clearTimeout(timer);
    attachments.clear();
    timers.clear();
  };
}
