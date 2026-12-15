import { catalogTimeframe, resolveCatalogInstrument } from './symbol-catalog';
import { createSymbolSearch } from './symbol-search-launcher';
import { registerOptionalChartExtensions } from './charts/optional-extensions';

import { normalizeLightweightLayout, resolveChartEngine, type QNextChartEngine } from './charts/chart-engine';
import type { QNextLightweightWorkspace } from './charts/lightweight-workspace';
import type { VelaWorkspace as VelaWorkspaceInstance } from '@luxalgo/vela/workspace';
import type { VelaSignalTrace as VelaSignalTraceInstance } from './charts/vela-signal-trace';
import { QNextProvider, createQNextReadScope, correctionKey, hasScopedCorrection } from './qnext-provider';
import { BrowserTabQuotes, installBrowserTab } from './browser-tab';
import { qnextBrowserLatencySnapshot, qnextFrameOpportunitySnapshot } from './live-latency';
import './style.css';
import { applyTheme, currentTheme } from './theme';
import { createScreenAwakeController } from './screen-awake';
import './indicator-templates.css';
import './theme.css';

declare global {
  interface Window {
    __QNEXT_CONFIG__?: {
      apiBase?: string;
      streamUrl?: string;
      chartEngine?: QNextChartEngine;
      symbol?: string;
      timeframe?: string;
      lightweightLayout?: 1 | 2 | 4;
      lightweightSync?: boolean;
      /** Diagnostic only; worker is the production default. */
      pineEngine?: 'worker' | 'main';
      /** Enables local-only Pine signal tracing; off by default. */
      pineTrace?: boolean;
    };
    __QNEXT_WORKSPACE__?: VelaWorkspaceInstance;
    __QNEXT_LIGHTWEIGHT_WORKSPACE__?: QNextLightweightWorkspace;
    __QNEXT_PINE_TRACE__?: VelaSignalTraceInstance;
    __QNEXT_INDICATOR_PROFILE__?: import('./indicator-profile').IndicatorProfile;
  }
}

interface WorkspaceSettings {
  chartEngine: QNextChartEngine;
  lightweightLayout: 1 | 2 | 4;
  lightweightSync: boolean;
}

const indicatorLabMode = new URLSearchParams(window.location.search).get('indicator_lab') === '1';
const screenAwake = createScreenAwakeController();
if (!indicatorLabMode) screenAwake.start();

const runtime = window.__QNEXT_CONFIG__ ?? {};
const defaultApiBase = window.location.pathname.replace(/\/+$/, '');

const fallbackTimeframes = [
  '5s', '15s', '30s', '1m', '2m', '3m', '5m', '15m', '30m', '1h', '1D',
];

const fallbackWorkspaceSettings: WorkspaceSettings = {
  chartEngine: 'vela',
  lightweightLayout: 1,
  lightweightSync: true,
};

async function loadEnabledTimeframes(): Promise<string[]> {
  const apiBase = (runtime.apiBase ?? defaultApiBase).replace(/\/+$/, '');
  try {
    const response = await fetch(`${apiBase}/api/v1/timeframes/`, {
      cache: 'no-store',
      headers: { Accept: 'application/json' },
    });
    if (!response.ok) {
      throw new Error(`HTTP ${response.status}`);
    }
    const payload = (await response.json()) as { timeframes?: unknown };
    if (!Array.isArray(payload.timeframes)) {
      throw new Error('invalid timeframe payload');
    }
    const enabled = payload.timeframes.filter(
      (value): value is string => typeof value === 'string' && value.trim() !== '',
    );
    if (enabled.length === 0 || !enabled.includes('1m')) {
      throw new Error('enabled timeframe list is empty or missing canonical 1m');
    }
    return enabled;
  } catch (error) {
    console.warn('QNext enabled timeframes unavailable; using defaults', error);
    return [...fallbackTimeframes];
  }
}

async function loadWorkspaceSettings(): Promise<WorkspaceSettings> {
  const apiBase = (runtime.apiBase ?? defaultApiBase).replace(/\/+$/, '');
  try {
    const response = await fetch(`${apiBase}/api/v1/workspace-settings/`, {
      cache: 'no-store',
      headers: { Accept: 'application/json' },
    });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    const payload = (await response.json()) as Partial<WorkspaceSettings>;
    const chartEngine =
      payload.chartEngine === 'lightweight' ||
      payload.chartEngine === 'auto' ||
      payload.chartEngine === 'vela'
        ? payload.chartEngine
        : fallbackWorkspaceSettings.chartEngine;
    const lightweightLayout = normalizeLightweightLayout(payload.lightweightLayout);
    const lightweightSync =
      typeof payload.lightweightSync === 'boolean'
        ? payload.lightweightSync
        : fallbackWorkspaceSettings.lightweightSync;
    return { chartEngine, lightweightLayout, lightweightSync };
  } catch (error) {
    console.warn('QNext workspace settings unavailable; using defaults', error);
    return { ...fallbackWorkspaceSettings };
  }
}

let indicatorManifestRequest: ReturnType<typeof fetchCustomIndicators> | undefined;
function loadCustomIndicators() {
  if (!indicatorManifestRequest) {
    indicatorManifestRequest = fetchCustomIndicators().finally(() => { indicatorManifestRequest = undefined; });
  }
  return indicatorManifestRequest;
}

async function fetchCustomIndicators() {
  const apiBase = (runtime.apiBase ?? defaultApiBase).replace(/\/+$/, '');
  try {
    const response = await fetch(`${apiBase}/api/v1/indicators/`, {
      cache: 'no-store',
      headers: { Accept: 'application/json' },
    });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    return await response.json() as {
      indicators: Array<{
        name: string;
        script: string;
        language: string;
        enabled: boolean;
        category: string;
      }>;
    };
  } catch (error) {
    console.warn('QNext custom indicators unavailable', error);
    return { indicators: [] };
  }
}

function createProvider(trace?: VelaSignalTraceInstance, quotes?: BrowserTabQuotes, readScope?: ReturnType<typeof createQNextReadScope>): QNextProvider {
  const provider: QNextProvider = new QNextProvider({
    apiBase: runtime.apiBase ?? defaultApiBase,
    streamUrl: runtime.streamUrl,
    readScope,
    historicalOnly: indicatorLabMode,
    onDeliveredBar: (ticker, timeframe, bar) => {
      trace?.providerBar(ticker, timeframe, bar);
      quotes?.observe(ticker, timeframe, bar, true, () => provider.tabFeed(ticker, timeframe));
    },
    onHistoryBar: (ticker, timeframe, bar) => {
      quotes?.observe(ticker, timeframe, bar, false, () => provider.tabFeed(ticker, timeframe));
    },
  });
  return provider;
}

function resolveInitialTimeframe(timeframes: string[]): string {
  return runtime.timeframe && timeframes.includes(runtime.timeframe)
    ? runtime.timeframe
    : timeframes.includes('1m')
      ? '1m'
      : timeframes[0];
}

async function bootstrapVela(timeframes: string[]) {
  // Vela, its scripting engine and integrations belong to this runtime only.
  const {
    registerIcon, registerWidgetAction, VelaWorkspace, clockCorrection,
    createQNextPineEngine, resolveQNextPineMode, withConfirmedMtfRecompute,
    VELA_INITIAL_HISTORY, installVelaPanHistory, VelaSignalTrace, installVelaSignalTrace,
    QNextIndicatorEngine, mountIntelligenceLabShadowBridge, registerVelaAppearanceAction,
    registerVelaScreenAwakeAction, installVelaWheelZoomControl, registerVelaZoomSettings,
    registerIndicatorTemplates, registerVelaChartAlertAction, syncVelaChartAlertAction,
    velaChartAlerts, withChartAlertSwitch,
    readIndicatorPriceLabels, registerIndicatorPriceLabelAction, withIndicatorPriceLabels,
  } = await import('./vela-runtime');
  const pineTrace = runtime.pineTrace === true || new URLSearchParams(window.location.search).get('pine_trace') === '1'
    ? new VelaSignalTrace()
    : undefined;
  if (pineTrace) window.__QNEXT_PINE_TRACE__ = pineTrace;
  const profile = new URLSearchParams(window.location.search).get('indicator_profile') === '1'
    ? new (await import('./indicator-profile')).IndicatorProfile()
    : undefined;
  if (profile) window.__QNEXT_INDICATOR_PROFILE__ = profile;
  const recoveryMode = new URLSearchParams(window.location.search).get('chartRecovery') === '1';
  if (!recoveryMode && !indicatorLabMode) {
    await registerOptionalChartExtensions([
      { name: 'CaliCells', load: async () => (await import('./charts/calicells/vela-calicells')).registerCaliCells },
      { name: 'CaliCells probability', load: async () => (await import('./charts/calicells/vela-probability-heatmap')).registerCaliProbabilityHeatmap },
      { name: 'Captured Footprint', load: async () => (await import('./charts/calicells/vela-footprint')).registerCapturedFootprint },
      { name: 'CaliTrend', load: async () => (await import('./charts/calicells/vela-trend')).registerCaliTrend },
      { name: 'Smart Zones', load: async () => (await import('./charts/smart-zones')).registerSmartZones },
    ], (name, error) => console.warn(`QNext optional chart extension unavailable: ${name}`, error));
  }
  if (!indicatorLabMode) {
    // Vela owns the bounded sync/retry cadence; never poll per candle.
    const base = (runtime.apiBase ?? defaultApiBase).replace(/\/+$/, '');
    void clockCorrection.setServerTimeSource(async () => {
      const response = await fetch(base + '/api/v1/timeframes/', {
        cache: 'no-store', signal: AbortSignal.timeout(4000),
        headers: {Accept:'application/json'},
      });
      if (!response.ok) throw Error('Server clock unavailable');
      const payload = await response.json();
      if (!Number.isSafeInteger(payload.server_time_ms) || payload.server_time_ms < 1e12) throw Error('Invalid server clock');
      return payload.server_time_ms;
    });
    window.addEventListener('pagehide', event => {
      if (!event.persisted) void clockCorrection.setServerTimeSource(null);
    }, {once:true});
  }
  const indicatorPriceLabels = readIndicatorPriceLabels();
  registerIndicatorPriceLabelAction(indicatorPriceLabels);
  registerVelaAppearanceAction();
  registerVelaZoomSettings();
  if (!indicatorLabMode) registerVelaScreenAwakeAction(screenAwake);
  if (!indicatorLabMode) registerVelaChartAlertAction(velaChartAlerts);
  const disposeWheelZoom = installVelaWheelZoomControl(document.getElementById('app')!);
  window.addEventListener('pagehide', disposeWheelZoom, { once: true });
  const quotes = new BrowserTabQuotes();
  let workspace: VelaWorkspaceInstance;
  if (!indicatorLabMode) registerIndicatorTemplates(() => workspace);
  const readScope = createQNextReadScope();
  const catalogProvider = createProvider(undefined, undefined, readScope);
  const search = createSymbolSearch(() => catalogProvider.listCatalog(), async entry => {
    const chart = workspace.chart;
    await chart.setMarket({symbol:entry.instrument_id,timeframe:catalogTimeframe(entry,chart.market.timeframe ?? '1m')});
  });
  registerIcon('qnext-symbol-search','<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2"><circle cx="10" cy="10" r="6"/><path d="m15 15 6 6"/></svg>');
  registerWidgetAction({id:'qnext.symbol.search',target:'topbar',label:'Symbol Search',icon:'qnext-symbol-search',iconOnly:true,align:'left',order:0,run:search.open});
  window.addEventListener('pagehide',search.dispose,{once:true});
  workspace = new VelaWorkspace('#app', {
    layout: false,
    symbol: runtime.symbol ?? 'NSE:NIFTY',
    timeframe: resolveInitialTimeframe(timeframes),
    bars: VELA_INITIAL_HISTORY,
    timeframes,
    live: !indicatorLabMode,
    theme: currentTheme(),
    timezone: 'exchange',
    providers: {
      qnext: () => createProvider(pineTrace, indicatorLabMode ? undefined : quotes, readScope),
    },
    engines: {
      qnext: () => {
        const engine = withChartAlertSwitch(new QNextIndicatorEngine(() => readScope.historyRevision), velaChartAlerts, indicatorLabMode);
        const guarded = withIndicatorPriceLabels(engine, indicatorPriceLabels);
        return profile ? profile.wrap(guarded, 'qnext') : guarded;
      },
      pine: () => {
        const mode = resolveQNextPineMode(runtime.pineEngine);
        const engine = withChartAlertSwitch(
          withConfirmedMtfRecompute(createQNextPineEngine(mode, pineTrace),
            () => readScope.historyRevision, () => readScope.correctionRevision, {
              resolveKey: async (symbol, timeframe) => correctionKey(await catalogProvider.resolveInstrumentID(symbol), timeframe),
              // The worker shares fetchSeries across sessions; its callbacks
              // cannot identify the requesting script. Be conservative there.
              changedSince: (keys, since) => mode === 'worker' || hasScopedCorrection(readScope, keys, since),
              subscribeCorrections: listener => {
                readScope.correctionListeners.add(listener);
                return () => { readScope.correctionListeners.delete(listener); };
              },
            }),
          velaChartAlerts, indicatorLabMode,
        );
        const guarded = withIndicatorPriceLabels(engine, indicatorPriceLabels);
        return profile ? profile.wrap(guarded, 'pine') : guarded;
      },
    },
    indicators: loadCustomIndicators,
    persist: indicatorLabMode ? 'qnext-indicator-lab-v1' : recoveryMode ? 'qnext-workspace-recovery-v1' : 'qnext-workspace-v2',
    topbar: {
      left: indicatorLabMode ? ['qnext.symbol.search', 'symbol', 'timeframes', 'style', 'indicators', 'undo-redo'] : ['qnext.symbol.search', 'symbol', 'timeframes', 'style', 'indicators', 'qnext.indicator.templates', 'undo-redo'],
      // Zoom action sits immediately before the Data Window / Object Tree buttons.
      right: indicatorLabMode ? ['qnext.price-labels.toggle', 'qnext.zoom.open', 'panels', 'screenshot', 'fullscreen'] : ['qnext.price-labels.toggle', 'actions', 'alerts', 'qnext.alerts.toggle', 'qnext.screen-awake.toggle', 'qnext.zoom.open', 'panels', 'screenshot', 'fullscreen'],
    },
  });

  window.__QNEXT_WORKSPACE__ = workspace;
  if (indicatorLabMode) {
    document.title = 'QNeXT Indicator Lab (historical)';
    const disposeHistory = installVelaPanHistory(workspace);
    window.addEventListener('pagehide', event => {
      if (event.persisted) return;
      disposeHistory();
      workspace.destroy();
    });
    return; // No tab quote subscriptions or Shadow-Live observations in the lab.
  }
  const tab = installBrowserTab(quotes, () => workspace.chart.market);
  // Selection changes are immediate; regular updates are limited to 1 Hz.
  const tabCharts = new Map<typeof workspace.chart, () => void>();
  const syncTabCharts = () => {
    const charts = new Set(workspace.cells().map(cell => cell.chart));
    for (const [chart, off] of tabCharts) if (!charts.has(chart)) { off(); tabCharts.delete(chart); }
    for (const chart of charts) if (!tabCharts.has(chart)) tabCharts.set(chart, chart.on('market:changed', tab.selectionChanged));
    tab.selectionChanged();
  };
  syncTabCharts();
  const offTabCreated = workspace.on('cell:created', syncTabCharts);
  const offTabDestroyed = workspace.on('cell:destroyed', syncTabCharts);
  window.addEventListener('pagehide', event => {
    if (event.persisted) return;
    offTabCreated(); offTabDestroyed();
    for (const off of tabCharts.values()) off();
    tabCharts.clear(); tab.dispose();
  });
  syncVelaChartAlertAction();
  installVelaPanHistory(workspace);
  if (pineTrace) installVelaSignalTrace(workspace, pineTrace);
  const labResolverProvider = catalogProvider;
  // Keep Shadow-Live collection for Admin/Intelligence Lab, but do not mount
  // the floating public chart status or the manual Send to Lab widget.
  mountIntelligenceLabShadowBridge(
    workspace as unknown as Parameters<typeof mountIntelligenceLabShadowBridge>[0],
    (symbol) => labResolverProvider.resolveInstrumentID(symbol),
    (instrumentID, timeframe, range) =>
      labResolverProvider.getCanonicalBars(instrumentID, timeframe, range),
    (instrumentID, timeframe, range) =>
      labResolverProvider.getBars(instrumentID, timeframe, range),
  );
}

async function bootstrapLightweight(
  timeframes: string[],
  settings: WorkspaceSettings,
) {
  const app = document.querySelector<HTMLElement>('#app');
  if (!app) throw new Error('QNext workspace root #app not found');

  const quotes = new BrowserTabQuotes();
  const provider = createProvider(undefined, quotes);
  let initialTicker = runtime.symbol ?? 'NSE:NIFTY';
  const initialTimeframe = resolveInitialTimeframe(timeframes);

  const loadCatalog = async (): Promise<Awaited<ReturnType<QNextProvider['listCatalog']>>> => {
    let symbols: Awaited<ReturnType<QNextProvider['listCatalog']>> = [];
    try {
      symbols = await provider.listCatalog();
      initialTicker = resolveCatalogInstrument(symbols,initialTicker).instrument_id;
    } catch (error) {
      console.warn('QNext symbol catalog unavailable; using configured symbol', error);
      // Keep the configured chart request, never fabricate a directory entry.
    }
    return symbols;
  };
  const [{ QNextLightweightWorkspace }, symbols] = await Promise.all([
    import('./charts/lightweight-workspace'),
    loadCatalog(),
  ]);

  const query = new URLSearchParams(window.location.search);
  const layout = normalizeLightweightLayout(
    query.get('layout') ?? runtime.lightweightLayout ?? settings.lightweightLayout,
  );
  const querySync = query.get('sync');
  const syncCharts = querySync === null
    ? runtime.lightweightSync ?? settings.lightweightSync
    : querySync !== '0' && querySync !== 'false';

  let workspace: QNextLightweightWorkspace;
  const tab = installBrowserTab(quotes, () => workspace?.activeMarket());
  workspace = new QNextLightweightWorkspace({
    container: app,
    provider,
    screenAwake,
    apiBase: runtime.apiBase ?? defaultApiBase,
    symbols,
    timeframes,
    initialTicker,
    initialTimeframe,
    initialLayout: layout,
    syncCharts,
    onActiveMarketChange: tab.selectionChanged,
  });
  window.addEventListener('pagehide', event => { if (!event.persisted) tab.dispose(); });

  await workspace.mount();
  window.__QNEXT_LIGHTWEIGHT_WORKSPACE__ = workspace;
}

async function bootstrap() {
  // Browser-local DevTools diagnostic. Never mixes server/client clocks.
  (window as Window & { __QNEXT_LATENCY__?: typeof qnextBrowserLatencySnapshot }).__QNEXT_LATENCY__ =
    qnextBrowserLatencySnapshot;
  (window as Window & { __QNEXT_FRAME_OPPORTUNITY__?: typeof qnextFrameOpportunitySnapshot }).__QNEXT_FRAME_OPPORTUNITY__ =
    qnextFrameOpportunitySnapshot;
  const [timeframes, settings] = await Promise.all([
    loadEnabledTimeframes(),
    loadWorkspaceSettings(),
  ]);
  const engine = indicatorLabMode ? 'vela' : resolveChartEngine(runtime.chartEngine ?? settings.chartEngine);

  if (engine === 'lightweight') {
    await bootstrapLightweight(timeframes, settings);
    return;
  }

  await bootstrapVela(timeframes);
}

applyTheme();
void bootstrap().catch(error => {
  console.error('QNext chart workspace startup failed', error);
  const app = document.getElementById('app');
  if (!app) return;
  // A visible recovery route is preferable to a blank workspace. Keep
  // the original workspace settings, templates and historical data intact.
  const panel = document.createElement('section');
  panel.setAttribute('role', 'alert');
  panel.style.cssText = 'position:absolute;inset:0;z-index:10000;display:grid;place-content:center;gap:12px;padding:24px;background:#171717;color:#f5f5f5;text-align:center';
  const title = document.createElement('h2');
  title.textContent = 'QNext chart could not initialize';
  const message = document.createElement('p');
  message.textContent = 'Try chart recovery or switch to the alternative renderer. Your saved workspace is preserved.';
  panel.append(title, message);
  for (const [label, engine, recovery] of [
    ['Open Vela recovery', 'vela', true],
    ['Open Lightweight chart', 'lightweight', false],
  ] as const) {
    const url = new URL(window.location.href);
    url.searchParams.set('chartEngine', engine);
    if (recovery) url.searchParams.set('chartRecovery', '1');
    else url.searchParams.delete('chartRecovery');
    const link = document.createElement('a');
    link.href = url.href;
    link.textContent = label;
    link.style.cssText = 'color:#93c5fd;text-decoration:underline';
    panel.append(link);
  }
  app.append(panel);
});
