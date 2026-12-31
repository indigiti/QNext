import type { VelaWorkspace } from '@luxalgo/vela/workspace';
import { nextVelaHistoryDepth, VELA_INITIAL_HISTORY, VELA_MAX_HISTORY } from './history-pagination';

// Vela 0.11.2 owns live updates, hidden-tab gap healing, and viewport policy.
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
    const cells = workspace.cells();
    const liveCharts = new Set(cells.map((cell) => cell.chart));
    for (const [chart, unbind] of attachments) {
      if (liveCharts.has(chart as typeof workspace.chart)) continue;
      unbind.forEach((dispose) => dispose());
      const timer = timers.get(chart);
      if (timer) clearTimeout(timer);
      timers.delete(chart);
      attachments.delete(chart);
    }

    for (const cell of cells) {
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
      let requestSerial = 0;
      let continuationBudget = 0;
      let disposed = false;
      let pendingRange: { from: number; to: number } | undefined;
      let symbol = chart.market.symbol;
      let timeframe = chart.market.timeframe;
      const sameMarket = () => symbol === chart.market.symbol && timeframe === chart.market.timeframe;
      const cancelTimer = () => {
        const timer = timers.get(chart);
        if (timer) clearTimeout(timer);
        timers.delete(chart);
      };
      const deferRetry = (delay: number) => {
        retryAt = Date.now() + delay;
        inFlight = false;
      };

      const nearEdge = (range: { from: number; to: number } | undefined, edge: number | null): boolean => {
        if (!range || edge === null || !Number.isFinite(range.from) || !Number.isFinite(range.to)) return false;
        const width = range.to - range.from;
        return width > 0 && range.from <= edge + width * 0.65;
      };
      const refreshEdge = (): number | null => {
        const edge = loadedEdge();
        if (edge !== null) oldest = oldest === null ? edge : Math.min(oldest, edge);
        return oldest;
      };
      const scheduleExtension = () => {
        if (disposed || !sameMarket() || inFlight || Date.now() < retryAt ||
            chart.replay?.state?.active || timers.has(chart)) return;
        const requestedGeneration = generation;
        timers.set(chart, setTimeout(() => {
          timers.delete(chart);
          if (disposed || requestedGeneration !== generation || !sameMarket() ||
              inFlight || Date.now() < retryAt || chart.replay?.state?.active) return;
          if (!nearEdge(pendingRange, refreshEdge())) return;
          const requested = Math.max(depth, chart.market.bars ?? VELA_INITIAL_HISTORY);
          // Keep the native Vela depth and memory cap. A same-depth request is a no-op.
          const target = nextVelaHistoryDepth(requested);
          if (target <= requested || target > VELA_MAX_HISTORY) return;
          const serial = ++requestSerial;
          beforeLoad = lastLoaded;
          depth = target;
          inFlight = true;
          void chart.setMarket({ bars: target }).then(async () => {
            await chart.historyComplete?.();
            if (disposed || requestedGeneration !== generation || serial !== requestSerial ||
                !sameMarket()) return;
            if (inFlight) deferRetry(5_000);
          }).catch((error) => {
            if (disposed || requestedGeneration !== generation || serial !== requestSerial ||
                !sameMarket()) return;
            continuationBudget = 0;
            // A rejected request that never committed its market depth must
            // retry the same page, not jump to a larger allocation.
            depth = chart.market.bars ?? requested;
            deferRetry(5_000);
            console.warn('QNext Vela historical pan load failed', error);
          });
        }, 140));
      };

      const disposers = [
        chart.on('history:complete', (event) => {
          if (!sameMarket()) return;
          const previousOldest = oldest;
          const wasInFlight = inFlight;
          oldest = Number.isFinite(event.oldestTime) && event.oldestTime > 0
            ? event.oldestTime : loadedEdge();
          const older = oldest !== null && previousOldest !== null && oldest < previousOldest;
          const progressed = event.barsLoaded > beforeLoad || older;
          if (event.reason === 'aborted') { continuationBudget = 0; deferRetry(5_000); }
          else if (event.reason === 'genesis' || (inFlight && !progressed)) {
            continuationBudget = 0;
            deferRetry(30_000);
          } else { retryAt = 0; inFlight = false; }
          lastLoaded = event.barsLoaded;
          // One bounded follow-up after genuine older-data progress. This
          // fills a still-visible left margin without requiring another drag,
          // but never loops through sparse/empty sessions.
          if (wasInFlight && older && continuationBudget > 0 && Date.now() >= retryAt &&
              nearEdge(pendingRange, oldest)) {
            continuationBudget--;
            scheduleExtension();
          }
        }),
        chart.on('market:changed', () => {
          generation++;
          requestSerial++;
          continuationBudget = 0;
          symbol = chart.market.symbol;
          timeframe = chart.market.timeframe;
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
          refreshEdge();
          pendingRange = range;
          if (disposed || !sameMarket() || inFlight || Date.now() < retryAt ||
              chart.replay?.state?.active || !shouldFetchOlderVela(range, previous, oldest) ||
              timers.has(chart)) return;
          continuationBudget = 1;
          scheduleExtension();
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
