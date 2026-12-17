export type ServiceAction = 'start' | 'stop' | 'restart';

export const OPS_AUTH_REJECTED_EVENT = 'qnext-ops-auth-rejected';
export const OPS_AUTH_RESTORED_EVENT = 'qnext-ops-auth-restored';

let authRejected = false;

function rejectStoredAdminSession(force = false): void {
  if (!force && typeof globalThis.document === 'undefined') return;
  if (authRejected) return;
  authRejected = true;
  try {
    globalThis.sessionStorage?.removeItem('qnext-ops-token');
  } catch {
    // Session storage can be unavailable under hardened browser policies.
  }
  try {
    globalThis.dispatchEvent?.(new CustomEvent(OPS_AUTH_REJECTED_EVENT));
  } catch {
    // CustomEvent may be unavailable in non-browser test/runtime contexts.
  }
}

function restoreAdminSession(): void {
  const changed = authRejected;
  authRejected = false;
  if (!changed) return;
  try {
    globalThis.dispatchEvent?.(new CustomEvent(OPS_AUTH_RESTORED_EVENT));
  } catch {
    // CustomEvent may be unavailable in non-browser test/runtime contexts.
  }
}

export interface Probe {
  ok: boolean;
  status?: number;
  error?: string;
  body?: unknown;
}

export interface RuntimeOperation {
  request_id: string;
  action: ServiceAction;
  state: 'QUEUED' | 'RUNNING' | 'SUCCEEDED' | 'FAILED' | 'UNVERIFIED';
  requested_at: string;
  checked_at: string;
}

export interface OpsStatus {
  release: {
    current: string | null;
    available: string[];
    mode?: 'staged' | 'direct';
  };
  service: {
    ok: boolean;
    state: string;
    output?: string;
    operation?: RuntimeOperation | null;
    desired_state?: string;
  };
  marketCore: {
    health: Probe;
    ready: Probe;
    version: Probe;
  };
  storageRoot: string;
  configPath: string;
  host: {
    processControl: boolean;
    cronControl: boolean;
    controlMode: 'direct' | 'cron' | 'setup';
    helperAvailable: boolean;
    helperPath: string;
    cronCommand: string;
    supervisor_identity?: { state: 'MATCH' | 'MISMATCH' | 'UNVERIFIED'; checked_at: string | null };
  };
}

export interface StorageDayRow {
  date: string;
  bytes: number;
  files: number;
  timeframes: string[];
  modified_at: string | null;
  active_files: number;
  quarantined_files: number;
  kept: boolean;
  protected: boolean;
  state: 'active' | 'quarantined' | 'mixed';
  removal_eligible: boolean;
  manual_remove_eligible?: boolean;
}

export interface StorageDayInventory {
  symbol: string | null;
  symbols: string[];
  days: StorageDayRow[];
  complete: boolean;
  minimum_age_days: number;
  manual_remove_min_age_days?: number;
  manual_pending?: boolean;
  recycle_dispatch?: { state: string; heartbeat_age_seconds: number | null; checked_at: string | null };
  manual_actions_enabled?: boolean;
  permanent_market_history?: boolean;
  manual_remove?: { state: string; symbol: string; date: string; scope?: string; include_expired_recovery?: boolean; checked_at?: string; requested_at?: string; reclaimed_bytes?: number; deleted_files?: number; error?: string } | null;
  actions_enabled: boolean;
  notice: string;
}

type StorageInventoryCount = { allocated_bytes: number; apparent_bytes: number; files: number };
export interface FullStorageInventory {
  checked_at: string;
  complete: boolean;
  stale: boolean;
  total: StorageInventoryCount;
  depth_two: Array<[string, StorageInventoryCount]>;
  market_timeframes: Array<[string, StorageInventoryCount]>;
  research_datasets?: Array<[string, StorageInventoryCount]>;
  dated_market_data?: Array<[string, Record<string, number>]>;
  dated_market_data_truncated?: boolean;
  undated_storage_allocated_bytes?: number;
  candle_cutoff_30d_utc?: string;
  expired_raw_preview: StorageInventoryCount & { keep_days: number; cutoff_utc: string };
}
export interface StoragePolicy {
  online_recycle_daily?: boolean;
  canonical_dependency_from_utc?: string;
  schema: 'QNEXT.STORAGE.POLICY/1';
  raw_days: number | null;
  raw_capture?: 'inherit' | 'off' | 'on';
  option_sampling: 'inherit' | '1s+15s' | '15s' | 'off';
  archive_enabled: boolean;
  archive_after_days: number;
  research_auto_retire: boolean;
  chart_cleanup?: 'off' | 'verify' | 'local' | 'external';
  chart_cleanup_run?: string;
  log_rotation_enabled: boolean;
  log_expiry_enabled: boolean;
  log_keep_days: number;
  quant_quarantine_days: number | null;
  lab_quarantine_days: number | null;
  warning_percent: number;
  critical_percent: number;
}
export interface StoragePolicyResponse {
  version?: string;
  policy: StoragePolicy;
  maintenance: Record<string, unknown>;
  actions_enabled: boolean;
  activation?: string;
}
export interface StorageHealthSnapshot {
  full_inventory?: FullStorageInventory | null;
  checked_at: string;
  storage_root: string;
  root_exists: boolean;
  php_can_read: boolean;
  php_can_write: boolean;
  disk_total_bytes: number | null;
  disk_free_bytes: number | null;
  disk_used_percent: number | null;
  scanned_bytes: number;
  scanned_files: number;
  scan_complete: boolean;
  last_modified_at: string | null;
  categories: Array<{ name: string; scanned_bytes: number; scanned_files: number; last_modified_at: string | null }>;
  warnings: string[];
  status: 'healthy' | 'warning' | 'unavailable';
}

export interface RuntimeDiagnostics {
  desiredState: 'running' | 'stopped';
  pid: number | null;
  pidAlive: boolean;
  pidPath: string;
  binaryPath: string | null;
  binaryFound: boolean;
  logPath: string;
  logLines: string[];
  cronHeartbeatAt: string | null;
  cronHeartbeatAgeSeconds: number | null;
  controlMode: 'direct' | 'cron' | 'setup';
  helperPath: string;
}

export interface FeedProviderSnapshot {
  observed?: number;
  received?: number;
  accepted?: number;
  errors?: number;
  last_event_time_ms?: number;
  last_received_time_ms?: number;
  last_price?: number;
}

export interface FeedInstrumentSnapshot {
  provider?: string;
  price?: number;
  last_event_time_ms?: number;
  last_received_time_ms?: number;
  quality?: string;
  synthetic_version?: string;
}

export interface RawRetentionStatus {
  enabled: boolean;
  mode?: string;
  keep_days: number;
  last_run_at?: string;
  last_error?: string;
  last_result?: {
    cutoff_date: string;
    scanned_files: number;
    deleted_files: number;
    reclaimed_bytes: number;
    skipped_recent: number;
    eligible_files?: number;
    eligible_bytes?: number;
    incomplete: boolean;
  };
}

export interface NSEMinuteSymbolSnapshot {
  symbol: string;
  instrument_id: string;
  asset_class: 'equity' | 'index';
  source: string;
  last_attempt_ms?: number;
  last_success_ms?: number;
  last_error?: string;
  scanned: number;
  missing: number;
  corrected: number;
  unchanged: number;
}

export interface NSEMinuteFeedSnapshot {
  enabled: boolean;
  mode: string;
  timeframe: string;
  refresh_interval_seconds?: number;
  running?: boolean;
  symbols?: NSEMinuteSymbolSnapshot[];
}

export interface FeedStatusBody {
  direct_feeds?: { feeds?: { spec: { adapter: string; instrument_id: string; enabled: boolean; record_1s?: boolean }; active: boolean; error?: string; provider?: string; exchange?: string; history_timeframes?: string[]; canonical_recording_timeframes?: string[] }[] };
  markets?: { symbol: string; exchange: string; underlying_instrument_id: string; synthetic_instrument_id: string }[];
  option_recording?: 'off' | '15s' | '1s+15s';
  raw_capture_configured?: boolean;
  nse_1m?: NSEMinuteFeedSnapshot;
  raw_retention?: RawRetentionStatus;
  live_configured: boolean;
  resilience_configured: boolean;
  nifty_instrument_id: string;
  synthetic_instrument_id: string;
  telemetry: {
    providers: Record<string, FeedProviderSnapshot>;
    instruments: Record<string, FeedInstrumentSnapshot>;
    synthetics?: Record<string, { value?: number; snapshot_at_ms?: number; quality?: string }>;
    system_flow?: { market_session?: { date_ist?: string; cash_phase?: string; cash_close?: string; derivative_close?: string } };
    synthetic?: {
      atm?: number;
      expiry?: string;
      generation?: number;
      pending_atm?: number;
      pending_expiry?: string;
      active_legs?: number;
      warm_subscriptions?: number;
    };
  };
  resilience: {
    active_authorities?: Record<string, string>;
    authority_states?: Record<string, string>;
    providers?: Record<string, FeedProviderSnapshot>;
  };
  gap_recovery?: {
    attempts?: number;
    successes?: number;
    failures?: number;
    recovered_bars?: number;
    last_recovered_bars?: number;
    last_from_ms?: number;
    last_to_ms?: number;
    last_cause?: string;
    last_error?: string;
    exact_tick_replay?: boolean;
    recovered_timeframes?: string[];
    non_exact_timeframes?: string[];
  };
}

export interface OKXGoldState {
  supported: boolean;
  version?: string;
  record_1s_supported?: boolean;
  record_1s?: boolean;
  running_record_1s?: boolean;
  configured: boolean;
  running_enabled: boolean;
  live: boolean;
  restart_required: boolean;
  can_restart: boolean;
  last_trade_ms: number | null;
  last_price: number | null;
  instrument_id: string;
  message: string;
}

export interface OKXGoldSaveResult {
  saved: boolean;
  changed: boolean;
  restart_queued: boolean;
  restart_output?: string;
  configured?: boolean;
  verified_live?: boolean;
  state?: OKXGoldState;
}

export interface FeedStatusResponse {
  ok: boolean;
  status?: number | null;
  error?: string;
  body?: FeedStatusBody;
}

export interface HistoricalRepairCounts {
  scanned: number;
  missing: number;
  corrected: number;
  unchanged: number;
}

export interface HistoricalRepairMarketResult {
  symbol: string;
  instrument_id: string;
  provider_key: string;
  timeframes: Record<string, HistoricalRepairCounts>;
}

export interface HistoricalRepairResult {
  days: number;
  markets: HistoricalRepairMarketResult[];
  started_at_ms: number;
  completed_at_ms: number;
  reason?: string;
}

export interface HistoricalRepairStatusResponse {
  ok: boolean;
  status?: number | null;
  error?: string;
  body?: {
    running?: boolean;
    days?: number;
    reason?: string;
    started_at_ms?: number;
    completed_at_ms?: number;
    last_error?: string;
    last_result?: HistoricalRepairResult;
  };
}

export interface ActiveMarkets {
  version?: string;
  available: string[];
  active: string[];
}

export interface ActiveMarketsSaveResult {
  saved: boolean;
  active: string[];
}

export interface CandleTimeframes {
  version?: string;
  recording_ids?: string[];
  one_second_disabled?: string[];
  available: string[];
  enabled: string[];
  protected: string[];
  defaults: string[];
}

export interface CandleTimeframesSaveResult {
  saved: boolean;
  enabled: string[];
  chartEnabled?: string[];
}

export interface ChartTimeframes {
  version?: string;
  available: string[];
  enabled: string[];
  candleEnabled: string[];
  defaults: string[];
}

export interface ChartTimeframesSaveResult {
  saved: boolean;
  enabled: string[];
}

export interface SecretWriteResult {
  stored: string[];
  resilienceConfigured?: boolean;
}

export interface CustomIndicatorDefaults {
  priceSource: string;
  emaLength: number;
  lookbackPeriod: number;
  stddevMultiplier: number;
  atrLength: number;
  atrMultiplier: number;
  upColor: string;
  downColor: string;
  colorBars: boolean;
}

export interface CustomIndicator {
  id: string;
  name: string;
  category: 'QNext';
  kind: 'adaptive-ema-qalg' | 'pine-v6' | 'indie-v5';
  language?: 'qnext' | 'pine' | 'indie';
  enabled: boolean;
  description?: string;
  defaults?: CustomIndicatorDefaults;
  script?: string;
  attribution?: string;
  license?: string;
  licenseUrl?: string;
}

export interface CustomIndicatorCatalog {
  schema: 'QNEXT.INDICATORS/1';
  revision: number;
  kinds: Array<{ id: string; label: string }>;
  indicators: CustomIndicator[];
}

export interface DhanStandbyCheck {
  ok: boolean;
  fresh?: boolean;
  ageMs?: number | null;
  received?: number;
  errors?: number;
  authority?: string | null;
  niftyInstrumentId?: string;
  safeForFailoverDrill?: boolean;
  reason?: string;
}

export interface BackendPerformanceReport {
  schema: 'QNEXT.PERFORMANCE/1';
  status: 'warming' | 'ready' | 'stale';
  message?: string;
  release?: { commit?: string; version?: string; started_at?: string };
  window?: { start_ms: number; end_ms: number; duration_ms: number; collected_samples: number };
  broker?: Record<string, number | null>;
  latencies?: Record<string, {
    new_samples: number | null;
    total_samples_since_restart: number | null;
    latest_p50_us: number | null;
    latest_p95_us: number | null;
    latest_p99_us: number | null;
  }>;
  provider_observations_delta?: number | null;
  counter_deltas?: Record<string, number | null>;
  persistence?: Record<string, number | null>;
  capture?: Record<string, number | null>;
  process_resources?: Record<string, number | null>;
  storage_runtime?: Record<string, number | boolean | null>;
  warnings?: string[];
  notes?: string[];
}

export interface APIOptions {
  base?: string;
  token?: string;
  fetcher?: typeof fetch;
}

export type DirectFeed = {
  adapter: 'okx-linear-swap' | 'bitunix-perpetual'; instrument_id: string; provider_key: string;
  enabled: boolean; record_1s: boolean;
};
export type DirectFeedConfig = { version: string; max_feeds: number; feeds: DirectFeed[]; activation: 'restart_required' };
export type DirectCatalog = {
  adapter: DirectFeed['adapter']; discovered_at: string;
  providers?: { adapter: DirectFeed['adapter']; exchange: string; state: 'DISCOVERED' | 'STAGING' | 'UNAVAILABLE'; count: number; history_timeframes?: string[]; discovery?: string }[];
  instruments: { instrument_id: string; provider_key: string; adapter?: DirectFeed['adapter']; candidate?: boolean; history_timeframes?: string[] }[];
};

export type MinuteSymbol = {symbol: string; name: string; provider_key: string; disabled?: boolean};
export type MinuteWatchlist = {version: string; enabled: boolean | null; symbols: MinuteSymbol[]; max_symbols: number; activation: 'restart_required'};

export type InstrumentSearchRow = {name:string; exchange:string; segment:string; trading_symbol:string; instrument_key:string; instrument_type:string};
export type InstrumentSearchResult = {instruments:InstrumentSearchRow[]; page:{page_number:number;total_pages:number;total_records:number}; observed_at:string};

// Coalesce only concurrent read-only telemetry on the same authenticated
// browser transport. Never cache results or join mutations/credential flows.
const sharedReads = new Map<string, Promise<unknown>>();
const coalescedRoutes = new Set(['/status', '/feed-status', '/storage-operation', '/history-repair', '/direct-feed-catalog', '/direct-feeds', '/minute-watchlist', '/active-markets', '/okx-xauusd', '/okx-xauusdt', '/storage-policy', '/storage-health', '/diagnostics']);

export class OpsAPI {
  private readonly base: string;
  private readonly token?: string;
  private readonly fetcher: typeof fetch;
  private readonly sharedTransport: boolean;
  // A session exchange belongs to this exact credential and transport.
  private sessionExchange: Promise<boolean> | null = null;

  constructor(options: APIOptions = {}) {
    this.base = (options.base ?? '/qnext/admin/api/index.php').replace(/\/$/, '');
    this.token = options.token;
    this.fetcher = options.fetcher ?? globalThis.fetch.bind(globalThis);
    this.sharedTransport = !options.fetcher && !options.token;
    if (this.token) restoreAdminSession();
  }

  setupStatus(): Promise<{ initialized: boolean }> {
    return this.request<{ initialized: boolean }>('/setup-status', {}, false);
  }

  initializeAdminToken(token: string): Promise<{ initialized: boolean }> {
    return this.request<{ initialized: boolean }>('/setup', {
      method: 'POST',
      body: JSON.stringify({ token }),
    }, false);
  }

  auditLog(): Promise<{events: {at:string; method:string; operation:string; http_status:number}[]}> {
    return this.request('/audit-log');
  }

  status(): Promise<OpsStatus> {
    return this.request<OpsStatus>('/status');
  }

  okxGold(): Promise<OKXGoldState> {
    return this.request<OKXGoldState>('/okx-xauusd');
  }

  saveOKXGold(enabled: boolean, record1s?: boolean, expectedVersion?: string): Promise<OKXGoldSaveResult> {
    return this.request<OKXGoldSaveResult>('/okx-xauusd', {
      method: 'PUT',
      body: JSON.stringify({ enabled, record_1s: record1s, expected_version: expectedVersion }),
    });
  }

  okxSwap(): Promise<OKXGoldState> {
    return this.request<OKXGoldState>('/okx-xauusdt');
  }

  saveOKXSwap(enabled: boolean, record1s?: boolean, expectedVersion?: string): Promise<OKXGoldSaveResult> {
    return this.request<OKXGoldSaveResult>('/okx-xauusdt', {
      method: 'PUT',
      body: JSON.stringify({ enabled, record_1s: record1s, expected_version: expectedVersion }),
    });
  }

  minuteWatchlist(): Promise<MinuteWatchlist> {
    return this.request('/minute-watchlist');
  }

  saveMinuteWatchlist(config: MinuteWatchlist, enabled: boolean): Promise<MinuteWatchlist> {
    return this.request('/minute-watchlist', {method: 'PUT', body: JSON.stringify({
      expected_version: config.version, enabled, symbols: config.symbols,
    })});
  }

  instrumentSearch(exchange: string, query: string, page: number): Promise<InstrumentSearchResult> {
    return this.request('/instrument-search/' + exchange + '/' + page + '/' + encodeURIComponent(query));
  }

  directFeeds(): Promise<DirectFeedConfig> {
    return this.request('/direct-feeds');
  }

  directCatalog(): Promise<DirectCatalog> {
    return this.request('/direct-feed-catalog');
  }

  saveDirectFeeds(config: DirectFeedConfig): Promise<DirectFeedConfig> {
    return this.request('/direct-feeds', { method: 'PUT', body: JSON.stringify({ expected_version: config.version, feeds: config.feeds }) });
  }

  getSessionPolicy(): Promise<SessionPolicyResponse> {
    return this.request<SessionPolicyResponse>('/session-policy');
  }

  appendSessionPolicy(payload: (SessionPolicyRule | { calendar_year: SessionCalendarYear } | { rollback_last: 'rule' | 'calendar' }) & { expected_version: string }): Promise<SessionPolicyResponse> {
    return this.request<SessionPolicyResponse>('/session-policy', {
      method: 'POST', body: JSON.stringify(payload),
    });
  }

  configSnapshot(): Promise<{ config: Record<string, unknown>; version: string }> {
    return this.request('/config-snapshot');
  }

  getConfig(): Promise<Record<string, unknown>> {
    return this.request<Record<string, unknown>>('/config');
  }

  storageOperation(): Promise<Pick<StorageDayInventory, 'manual_remove' | 'manual_pending' | 'recycle_dispatch' | 'manual_actions_enabled' | 'actions_enabled' | 'permanent_market_history'>> {
    return this.request('/storage-operation');
  }

  storageDays(symbol?: string): Promise<StorageDayInventory> {
    return this.request<StorageDayInventory>('/storage-days' + (symbol ? '/' + symbol : ''));
  }

  keepStorageDay(symbol: string, date: string, keep: boolean): Promise<{ ok: boolean }> {
    return this.request<{ ok: boolean }>('/storage-days/keep', {
      method: 'POST', body: JSON.stringify({ symbol, date, keep }),
    });
  }

  recycleStorage(): Promise<{ state: string; date: string }> {
    return this.request<{ state: string; date: string }>('/storage-days/recycle', {
      method: 'POST', body: JSON.stringify({ confirm: 'PERMANENTLY REMOVE EXPIRED HISTORY AND JOURNALS' }),
    });
  }

  removeStorageDay(symbol: string, date: string, scope: 'candles' | 'raw' | 'options' = 'candles'): Promise<{ state: string }> {
    return this.request<{ state: string }>('/storage-days/remove', {
      method: 'POST', body: JSON.stringify({ symbol, date, scope, confirm: 'PERMANENTLY REMOVE' }),
    });
  }

  moveStorageDay(symbol: string, date: string, action: 'quarantine' | 'restore'): Promise<{ ok: boolean; files: number }> {
    return this.request<{ ok: boolean; files: number }>('/storage-days/' + action, {
      method: 'POST', body: JSON.stringify({ symbol, date, confirm: 'I UNDERSTAND' }),
    });
  }

  intelligenceCleanup(scope: 'quant' | 'lab', payload: Record<string, unknown>): Promise<{ queued: boolean; requestId: string }> {
    const path = scope === 'quant' ? '/intelligence' : '/intelligence-lab';
    return this.request(path + '/cleanup', { method: 'POST', body: JSON.stringify(payload) });
  }

  intelligenceCleanupStatus(scope: 'quant' | 'lab'): Promise<{ operation?: { state?: string; action?: string; request_id?: string; error?: string; result?: Record<string, unknown> }; experiments?: Array<{ experiment_id: string; lifecycle_state: string }> }> {
    return this.request(scope === 'quant' ? '/intelligence' : '/intelligence-lab');
  }

  storagePolicy(): Promise<StoragePolicyResponse> {
    return this.request<StoragePolicyResponse>('/storage-policy');
  }

  saveStoragePolicy(policy: StoragePolicy & { confirm?: string; expected_version?: string }): Promise<StoragePolicyResponse> {
    return this.request<StoragePolicyResponse>('/storage-policy', { method: 'POST', body: JSON.stringify(policy) });
  }

  storageHealth(): Promise<StorageHealthSnapshot> {
    return this.request<StorageHealthSnapshot>('/storage-health');
  }

  diagnostics(): Promise<RuntimeDiagnostics> {
    return this.request<RuntimeDiagnostics>('/diagnostics');
  }

  feedStatus(): Promise<FeedStatusResponse> {
    return this.request<FeedStatusResponse>('/feed-status');
  }

  backendPerformanceReport(): Promise<BackendPerformanceReport> {
    return this.request<BackendPerformanceReport>('/performance-report');
  }

  captureBackendPerformanceReport(): Promise<BackendPerformanceReport> {
    return this.request<BackendPerformanceReport>('/performance-report', { method: 'POST' });
  }

  historicalRepairStatus(): Promise<HistoricalRepairStatusResponse> {
    return this.request<HistoricalRepairStatusResponse>('/history-repair');
  }

  runHistoricalRepair(days: 3 | 7 | 15 | 30, markets: string[] = [], intradayOnly = false): Promise<HistoricalRepairResult> {
    return this.request<HistoricalRepairResult>('/history-repair', {
      method: 'POST',
      body: JSON.stringify({ days, markets, intraday_only: intradayOnly }),
    });
  }

  activeMarkets(): Promise<ActiveMarkets> {
    return this.request<ActiveMarkets>('/active-markets');
  }

  saveActiveMarkets(active: string[], expectedVersion?: string): Promise<ActiveMarketsSaveResult> {
    return this.request<ActiveMarketsSaveResult>('/active-markets', {
      method: 'PUT',
      body: JSON.stringify({ active, expected_version: expectedVersion }),
    });
  }

  candleTimeframes(): Promise<CandleTimeframes> {
    return this.request<CandleTimeframes>('/candle-timeframes');
  }

  saveCandleTimeframes(enabled: string[], disabled?: string[], expectedVersion?: string): Promise<CandleTimeframesSaveResult> {
    return this.request<CandleTimeframesSaveResult>('/candle-timeframes', {
      method: 'PUT',
      body: JSON.stringify({ enabled, one_second_disabled: disabled, expected_version: expectedVersion }),
    });
  }

  chartTimeframes(): Promise<ChartTimeframes> {
    return this.request<ChartTimeframes>('/chart-timeframes');
  }

  saveChartTimeframes(enabled: string[], expectedVersion?: string): Promise<ChartTimeframesSaveResult> {
    return this.request<ChartTimeframesSaveResult>('/chart-timeframes', {
      method: 'PUT',
      body: JSON.stringify({ enabled, expected_version: expectedVersion }),
    });
  }

  verifyDhanStandby(): Promise<DhanStandbyCheck> {
    return this.request<DhanStandbyCheck>('/dhan-standby-check', { method: 'POST' });
  }

  customIndicators(): Promise<CustomIndicatorCatalog> {
    return this.request<CustomIndicatorCatalog>('/custom-indicators');
  }

  createCustomIndicator(indicator: CustomIndicator, expectedRevision?: number): Promise<{ saved: boolean; revision: number; indicator: CustomIndicator }> {
    return this.request('/custom-indicators', {
      method: 'POST',
      body: JSON.stringify({ ...indicator, expected_revision: expectedRevision }),
    });
  }

  updateCustomIndicator(id: string, indicator: Partial<CustomIndicator>, expectedRevision?: number): Promise<{ saved: boolean; revision: number; indicator: CustomIndicator }> {
    return this.request(`/custom-indicators/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify({ ...indicator, expected_revision: expectedRevision }),
    });
  }

  deleteCustomIndicator(id: string, expectedRevision?: number): Promise<{ deleted: boolean; revision: number; id: string }> {
    return this.request(`/custom-indicators/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      body: expectedRevision === undefined ? undefined : JSON.stringify({ expected_revision: expectedRevision }),
    });
  }

  saveConfig(config: Record<string, unknown>, expectedVersion?: string): Promise<{ saved: boolean }> {
    return this.request('/config', {
      method: 'PUT',
      body: JSON.stringify(expectedVersion ? { config, expected_version: expectedVersion } : config),
    });
  }

  saveSecrets(secrets: Record<string, string>): Promise<SecretWriteResult> {
    return this.request('/secrets', {
      method: 'POST',
      body: JSON.stringify(secrets),
    });
  }

  service(action: ServiceAction): Promise<{ ok: boolean; action: string; output: string; operation?: RuntimeOperation }> {
    return this.request(`/service/${action}`, { method: 'POST' });
  }

  smoke(): Promise<{ ok: boolean; probes: Record<string, Probe> }> {
    return this.request('/smoke', { method: 'POST' });
  }

  activateRelease(version: string): Promise<{ ok: boolean; version: string; output: string }> {
    return this.request(`/releases/${encodeURIComponent(version)}/activate`, { method: 'POST' });
  }

  rollback(): Promise<{ ok: boolean; output: string }> {
    return this.request('/rollback', { method: 'POST' });
  }

  private routeURL(path: string): string {
    const separator = this.base.includes('?') ? '&' : '?';
    return this.base + separator + 'route=' + encodeURIComponent(path);
  }

  private async establishSession(): Promise<boolean> {
    if (!this.token) return false;
    if (this.sessionExchange) return this.sessionExchange;

    this.sessionExchange = (async () => {
      try {
        const response = await this.fetcher(this.routeURL('/session'), {
          method: 'POST',
          headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
            'X-QNext-Admin-Request': '1',
          },
          body: JSON.stringify({ token: this.token }),
          credentials: 'same-origin',
          signal: AbortSignal.timeout(15_000),
        });
        if (!response.ok) return false;
        restoreAdminSession();
        return true;
      } catch {
        return false;
      }
    })();

    try {
      return await this.sessionExchange;
    } finally {
      this.sessionExchange = null;
    }
  }

  private async fetchRequest(
    path: string,
    init: RequestInit,
    includeToken: boolean,
    sendToken: boolean,
  ): Promise<Response> {
    const headers = new Headers(init.headers);
    headers.set('Accept', 'application/json');
    headers.set('X-QNext-Admin-Request', '1');
    if (init.body) {
      headers.set('Content-Type', 'application/json');
    }
    if (includeToken && sendToken && this.token) {
      headers.set('X-QNext-Ops-Token', this.token);
    }

    return this.fetcher(this.routeURL(path), {
      ...init,
      headers,
      credentials: 'same-origin',
      cache: 'no-store',
      signal: init.signal ?? AbortSignal.timeout(path === '/history-repair' && init.method === 'POST' ? 135_000 : (init.method && init.method !== 'GET' ? 45_000 : path === '/feed-status' ? 10_000 : 15_000)),
    });
  }

  async request<T>(path: string, init: RequestInit = {}, includeToken = true): Promise<T> {
    if (init.method && init.method !== 'GET' && init.method !== 'HEAD') {
      // A read started before a mutation cannot serve its post-mutation
      // verification. Clear references, not the requests themselves.
      const invalidate = () => {
        for (const key of sharedReads.keys()) if (key.startsWith(this.base + '|')) sharedReads.delete(key);
      };
      invalidate();
      try { return await this.executeRequest<T>(path, init, includeToken); }
      finally { invalidate(); }
    }
    if (!this.sharedTransport || !includeToken || authRejected || Object.keys(init).length !== 0 || !coalescedRoutes.has(path)) {
      return this.executeRequest<T>(path, init, includeToken);
    }
    const key = this.base + '|' + path;
    const existing = sharedReads.get(key);
    if (existing) return existing as Promise<T>;
    const pending = this.executeRequest<T>(path, init, includeToken);
    sharedReads.set(key, pending);
    try { return await pending; }
    finally { if (sharedReads.get(key) === pending) sharedReads.delete(key); }
  }

  private async executeRequest<T>(
    path: string,
    init: RequestInit = {},
    includeToken = true,
  ): Promise<T> {
    if (includeToken && authRejected && !this.token) {
      throw new Error('Admin authentication required');
    }

    let response = await this.fetchRequest(path, init, includeToken, true);
    if (response.status === 403 && includeToken && this.token) {
      const established = await this.establishSession();
      if (established) {
        response = await this.fetchRequest(path, init, includeToken, false);
      }
    }

    const text = await response.text();

    let payload: unknown = {};
    if (text) {
      try {
        payload = JSON.parse(text);
      } catch {
        const contentType = response.headers.get('Content-Type') ?? 'unknown';
        throw new Error(
          `Ops API returned non-JSON HTTP ${response.status} (${contentType}). Check /qnext/admin/api/index.php routing.`,
        );
      }
    }

    if (!response.ok) {
      if (response.status === 403 && includeToken) {
        rejectStoredAdminSession(Boolean(this.token));
      }
      const message =
        typeof payload === 'object' &&
        payload !== null &&
        'error' in payload &&
        typeof (payload as { error?: unknown }).error === 'string'
          ? (payload as { error: string }).error
          : `HTTP ${response.status}`;
      throw new Error(message);
    }
    if (includeToken) restoreAdminSession();
    return payload as T;
  }
}

export type SessionPolicyRule = {
  effective_from: string;
  derivative_close_minute: number;
  index_expiry_close_minute?: number;
  source: string;
};
export type SessionCalendarYear = {
  calendar_id: string;
  year: number;
  source: string;
  holidays: { date: string; name: string }[];
};
export type SessionPolicyResponse = {
  policy: { version: string; rules: SessionPolicyRule[]; calendar_years?: SessionCalendarYear[] };
  activation: 'future_reload_pending';
};
