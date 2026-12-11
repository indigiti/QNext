import { readLiveFeed } from './live-feed-snapshot';
import { buildFlow, type FlowFeed, type FlowHealthResponse, type FlowNode } from './system-flow-model';
import { OpsAPI, type OpsStatus, type StorageHealthSnapshot, type StoragePolicyResponse } from './api';
import { buildCertification, certificationSummary, type ReleaseManifest } from './live-certification-model';
import './system-flow-dashboard.css';

const esc = (value: unknown): string => String(value ?? '—').replace(/&/g, '&amp;')
  .replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#039;');
const root = '/qnext/api/v1/';
type Catalog = { symbols?: { instrument_id: string; ticker: string; type?: string; synthetic?: boolean }[] };
let selected = 'QNEXT:NIFTY-SYN+';
let symbols: NonNullable<Catalog['symbols']> = [];
let feed: FlowFeed | undefined;
let health: FlowHealthResponse | undefined;
let inFlight = false;
let lastFeed = 0;
let lastHealth = 0;
let error = '';
let healthError = '';
let catalogError = '';
let lastHealthSymbol = '';
let initialized = false;
let releaseManifest: ReleaseManifest | undefined;
let opsStatus: OpsStatus | undefined;
let identityAt = 0;
let identityAttempt = 0;
let storageAttempt = 0;
let storageHealth: StorageHealthSnapshot | undefined;
let storagePolicy: StoragePolicyResponse | undefined;
const certificationAPI = new OpsAPI({ base: window.__QNEXT_OPS_CONFIG__?.apiBase, fetcher: (input, init) =>
  fetch(input, { ...init, signal: AbortSignal.timeout(8_000) }) });

export function systemFlowMarkup(): string {
  return `<section id="ops-dashboard-card" class="ops-dashboard ops-control-room" data-ops-view="dashboard">
    <header class="flow-heading">
      <div><h2 tabindex="-1">Market operations</h2><p id="overview-session">Waiting for exchange session…</p></div>
      <button type="button" id="flow-refresh" class="secondary">Refresh</button>
    </header>
    <div class="overview-storage">
      <div><small>Local storage / target</small><strong id="overview-storage">Checking…</strong></div>
      <div><small>Optional research</small><strong id="overview-research">—</strong></div>
      <div><small>Recording</small><strong id="overview-recording">—</strong></div>
      <div><small>Cleanup</small><strong id="overview-cleanup">Checking…</strong></div>
      <button type="button" data-flow-route="storage">Manage storage</button>
    </div>
    <section class="overview-market" aria-labelledby="overview-market-title">
      <div class="flow-heading"><h3 id="overview-market-title">NSE / BSE · enabled markets</h3><button class="secondary" type="button" data-flow-route="market">Manage symbols</button></div>
      <div class="storage-table-wrap"><table class="storage-table"><thead><tr><th>Exchange</th><th>Index</th><th>Cash</th><th>SYN</th><th>SYN+</th></tr></thead><tbody id="overview-market-rows"><tr><td colspan="5">Waiting for market data…</td></tr></tbody></table></div>
      <p class="flow-note">Last observed prices, not a claim of live delivery. Select candle health to investigate gaps.</p>
    </section>
    <details id="flow-advanced" class="storage-advanced"><summary>Candle health &amp; diagnostics</summary>
    <div class="flow-toolbar">
      <label for="flow-symbol">Instrument<select id="flow-symbol" aria-label="Trace instrument"><option value="QNEXT:NIFTY-SYN+">NIFTY-SYN+</option></select></label>
      <div><small>Market session (IST)</small><strong id="flow-session">Not observed</strong></div>
      <div><small>Persisted 5s</small><strong id="flow-persisted">—</strong></div>
      <div><small>Missing / degraded</small><strong id="flow-gaps">—</strong></div>
    </div>
    <div class="flow-incident" id="flow-incident" role="status">Waiting for runtime telemetry.</div>
    <div class="flow-toolbar">
      <div><small>Transport ownership</small><strong id="flow-mode">Checking</strong></div>
      <div><small>Telemetry sample</small><strong id="flow-sample">Not observed</strong></div>
      <div><small>Loaded market policy</small><strong id="flow-policy">Not observed</strong></div>
      <div><small>SYN+ candle authority</small><strong id="flow-canonical">Not observed</strong></div>
      <div><small>Research persistence</small><strong id="flow-research-writes">Not observed</strong></div>
    </div>
    <section class="flow-certification" aria-label="Live acceptance evidence">
      <h3>Live acceptance · selected instrument</h3>
      <p id="flow-cert-summary" class="flow-incident" role="status" data-state="unknown">Waiting for evidence.</p>
      <div class="flow-sideband flow-cert-rows" id="flow-cert-rows"></div>
      <p class="flow-note">Evidence only. Identity/readiness: 60s; feed/5s health reused. Browser, volume parity and host evidence require separate checks.</p>
    </section>
    <div class="flow-legend" aria-label="Flow state legend">
      <span data-state="live">Observed</span><span data-state="fault">Fault</span>
      <span data-state="degraded">Degraded</span><span data-state="waiting">Waiting</span>
      <span data-state="closed">Closed</span><span data-state="unknown">Unknown</span>
    </div>
    <div class="flow-diagram" id="flow-diagram" aria-label="Market data processing flow">
      ${['wire','receive','decode','subscriptions','price','formation','storage','publish','chart'].map((id, i) =>
        `<button class="flow-node" type="button" data-flow-node="${id}" data-state="unknown">
          <span class="flow-node-top"><span class="flow-step">${String(i+1).padStart(2,'0')}</span><span class="flow-state">Unknown</span></span>
          <strong class="flow-node-title">${esc(id)}</strong><small class="flow-detail">Awaiting telemetry</small>
          <span class="flow-open">Inspect layer <span aria-hidden="true">↗</span></span>
        </button>`).join('')}
    </div>
    <div class="flow-sideband">
      <div><small>Research queue</small><strong id="flow-queue">—</strong></div>
      <div><small>Upstox sockets</small><strong id="flow-upstox-sockets">—</strong></div>
      <div><small>Browser connections</small><strong id="flow-connections">—</strong></div>
    </div>
    <p class="flow-note">Feed sample: 5 seconds · persisted health: 15 seconds · updates pause when this page is hidden.
      Candle formation feeds persistence and chart publishing independently. Green means an observed signal, not a guarantee of end-to-end integrity. Historical gaps and current flow are separate.
      Browser chart receipt and uninstrumented layers remain unknown.</p>
    <div class="flow-links">
      <button type="button" data-flow-route="market">Market &amp; symbol health</button>
      <button type="button" data-flow-route="synthetic">Synthetic research</button>
      <button type="button" data-flow-route="candles">Candles &amp; repair</button>
      <button type="button" data-flow-route="diagnostics">Logs &amp; diagnostics</button>
      <button type="button" data-flow-route="storage">Storage &amp; retention</button>
      <button type="button" data-flow-route="runtime">Services</button>
      <button type="button" data-flow-route="releases">Deploy &amp; rollback</button>
    </div>
    </details>
  </section>`;
}

async function json<T>(url: URL): Promise<T> {
  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), 8_000);
  try {
    const response = await fetch(url, { credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' }, signal: controller.signal });
    if (!response.ok) throw new Error('HTTP ' + response.status);
    return await response.json() as T;
  } finally { window.clearTimeout(timer); }
}

function active(): boolean {
  return document.visibilityState === 'visible' && document.body.dataset.opsView === 'dashboard';
}
function set(id: string, value: string): void {
  const el = document.getElementById(id);
  if (el && el.textContent !== value) el.textContent = value;
}
function applyNode(node: FlowNode): void {
  const el = document.querySelector<HTMLButtonElement>('[data-flow-node="' + node.id + '"]');
  if (!el) return;
  el.dataset.state = node.state;
  el.dataset.flowRoute = node.route;
  el.querySelector('.flow-state')!.textContent = node.state;
  el.querySelector('.flow-node-title')!.textContent = node.title;
  el.querySelector('.flow-detail')!.textContent = node.detail;
}
function renderOverview(liveFeed: FlowFeed | undefined): void {
  const session = liveFeed?.telemetry?.system_flow?.market_session;
  set('overview-session', session ? (session.date_ist ?? '—') + ' · ' + (session.cash_phase ?? 'Unknown').replaceAll('_', ' ') + ' · IST' : 'Exchange session unavailable');
  const cell = (id: string): string => {
    const tick = liveFeed?.telemetry?.instruments?.[id];
    const syn = liveFeed?.telemetry?.synthetics?.[id];
    const price = tick?.price ?? syn?.value;
    const at = tick?.last_event_time_ms ?? syn?.snapshot_at_ms;
    const quality = tick?.quality ?? syn?.quality;
    return typeof price === 'number' && Number.isFinite(price) && typeof at === 'number' && at > 0
      ? '<strong>' + esc(price.toLocaleString('en-IN', {maximumFractionDigits: 2})) + '</strong><small>' + esc(new Date(at).toLocaleTimeString('en-IN', {timeZone:'Asia/Kolkata'})) + ' · ' + esc(quality ?? 'Observed') + '</small>' : 'Not observed';
  };
  const rows = (liveFeed?.markets ?? []).filter(m => ['NSE','BSE'].includes(m.exchange)).map(m =>
    '<tr><td>' + esc(m.exchange) + '</td><th scope="row">' + esc(m.symbol) + '</th><td>' + cell(m.underlying_instrument_id) + '</td><td>' + cell(m.synthetic_instrument_id) + '</td><td>' + (m.symbol === 'NIFTY' ? cell('QNEXT:NIFTY-SYN+') : '—') + '</td></tr>').join('');
  const table = document.getElementById('overview-market-rows');
  if (table) table.innerHTML = rows || '<tr><td colspan="5">' + (liveFeed ? 'No enabled Indian markets reported' : 'Market feed unavailable') + '</td></tr>';
  const full = storageHealth?.full_inventory;
  const gb = (bytes: number) => (bytes / 1e9).toFixed(1) + ' GB';
  const fresh = full?.complete && !full.stale;
  set('overview-storage', full && fresh ? gb(full.total.allocated_bytes) + ' / 10 GB' : 'Inventory unavailable');
  const optional = full?.research_datasets?.filter(([name]) => name === 'options/1s' || name === 'options/15s').reduce((n, [, value]) => n + value.allocated_bytes, 0);
  set('overview-research', fresh && optional !== undefined ? gb(optional) : '—');
  set('overview-recording', liveFeed?.option_recording?.toUpperCase() ?? 'Not reported');
  const maintenance = storagePolicy?.maintenance;
  const report = maintenance?.research_retirement as {state?: string} | undefined;
  set('overview-cleanup', !storagePolicy ? 'Not reported' : !storagePolicy.actions_enabled ? 'Host locked' : maintenance?.research_backup_ready !== true ? 'Backup required' : !storagePolicy.policy.research_auto_retire ? 'Not enabled' : (report?.state ?? 'Not run').replaceAll('_', ' '));
}

function diagnosticsOpen(): boolean {
  return Boolean(document.querySelector<HTMLDetailsElement>('#flow-advanced')?.open);
}
function render(): void {
  const now = Date.now();
  const liveFeed = !error && now - lastFeed <= 15_000 ? feed : undefined;
  renderOverview(liveFeed);
  if (!diagnosticsOpen()) return;
  const persisted = !healthError && now - lastHealth <= 30_000 && lastHealthSymbol === selected
    ? health?.symbols.find(s => s.instrument_id === selected) : undefined;
  const nodes = buildFlow(liveFeed, persisted, selected, now);
  nodes.forEach(applyNode);
  const certification = buildCertification({ now, symbol: selected, feed: liveFeed,
    health: persisted, healthGeneratedAt: health?.generated_at_ms, status: opsStatus,
    manifest: releaseManifest, identityAt, flowNodes: nodes });
  const summary = certificationSummary(certification);
  set('flow-cert-summary', summary.detail);
  const certSummary = document.getElementById('flow-cert-summary');
  if (certSummary) certSummary.dataset.state = summary.state;
  const certRows = document.getElementById('flow-cert-rows');
  if (certRows) {
    for (const row of certification) {
      let item = certRows.querySelector<HTMLElement>('[data-cert-id="' + row.id + '"]');
      if (!item) {
        item = document.createElement('div');
        item.dataset.certId = row.id;
        item.append(document.createElement('small'), document.createElement('strong'), document.createElement('small'));
        certRows.append(item);
      }
      item.dataset.state = row.state;
      const values = [row.title, row.state.toUpperCase(), row.detail];
      Array.from(item.children).forEach((child, index) => {
        if (child.textContent !== values[index]) child.textContent = values[index];
      });
    }
  }
  const fault = nodes.find(n => n.state === 'fault');
  const degraded = nodes.find(n => n.state === 'degraded');
  const waiting = nodes.find(n => n.state === 'waiting');
  const unknown = nodes.find(n => n.state === 'unknown');
  const issue = fault ?? degraded ?? waiting ?? unknown;
  const missingWorker = selected.endsWith('-SYN+') && Boolean(liveFeed?.telemetry?.system_flow?.upstox) && !liveFeed?.telemetry?.system_flow?.shared_research;
  set('flow-incident', error ? 'Feed telemetry unavailable: ' + error : healthError ? 'Persisted health unavailable: ' + healthError :
    catalogError ? 'Symbol catalog unavailable: ' + catalogError :
    missingWorker ? 'Shared SYN+ worker not observed — inspect deployment mode and Market Core startup before candle storage.' :
    issue ? 'Inspect ' + issue.title + ' · ' + issue.detail : 'All measured stages reporting');
  const incident = document.getElementById('flow-incident');
  if (incident) incident.dataset.state = error || healthError || catalogError || missingWorker ? 'fault' : issue?.state ?? 'live';
  const t = liveFeed?.telemetry;
  const r = t?.system_flow?.shared_research;
  const wire = t?.system_flow?.upstox;
  set('flow-upstox-sockets', wire?.pool ? (wire.active_connections ?? '—') + ' / ' + (wire.desired_connections ?? '—') + ' active · max ' + (wire.max_connections ?? '—') :
    wire?.active != null ? (wire.active ? '1 active' : '0 active') : '—');
  set('flow-mode', r ? (wire?.pool ? 'Shared pool configured' : 'Shared worker configured') : t?.system_flow?.upstox ? 'Shared worker not observed' : 'Not reported');
  set('flow-sample', liveFeed ? new Date(lastFeed).toLocaleTimeString() : 'Unavailable');
  const session = t?.system_flow?.market_session;
  set('flow-policy', session ? (session.policy_version ?? session.calendar_version ?? 'Unknown') +
    (session.certified_until ? ' · certified until ' + session.certified_until + ' (exclusive)' : '') : 'Not reported');
  const selectedSynthetic = t?.synthetics?.[selected];
  const canonicalActive = selected.endsWith('-SYN+') ? selectedSynthetic?.canonical_candle_pipeline : undefined;
  set('flow-canonical', !selected.endsWith('-SYN+') ? 'Select SYN+ to inspect' :
    canonicalActive === true ? 'Canonical active · ' + (selectedSynthetic?.recovery_snapshots ?? 0) + ' replayed snapshots' :
      selectedSynthetic?.canonical_activation_blocker ? 'Legacy retained · ' + selectedSynthetic.canonical_activation_blocker :
        canonicalActive === false ? 'Legacy active' : 'Not reported');
  set('flow-research-writes', r?.parallel_boundary_writes === true ? 'Parallel durable writes active' :
    r?.parallel_boundary_writes === false ? 'Serial durable writes active' : 'Not reported');
  const expiry = selectedSynthetic?.expiry;
  const isSynthetic = selected.endsWith('-SYN') || selected.endsWith('-SYN+');
  const sourceClose = isSynthetic
    ? expiry && expiry === session?.date_ist && expiry >= '2026-12-07' ? (session?.index_expiry_close ?? '15:30') + ' (expiry)' : session?.derivative_close
    : session?.cash_close;
  set('flow-session', session ? (session.cash_phase ?? 'Unknown') + ' · ' +
    (sourceClose ?? 'Unknown') + ' close' + (isSynthetic && !expiry ? ' (expiry unverified)' : '') : 'Not reported');
  set('flow-persisted', persisted ? persisted.present + ' / ' + persisted.expected : '—');
  set('flow-gaps', persisted ? persisted.missing + ' / ' + persisted.degraded : '—');
  set('flow-queue', r ? (r.queued ?? '—') + ' / ' + (r.capacity ?? '—') + ' · ' + (r.total_dropped ?? r.dropped ?? 0) + ' dropped' : '—');
  set('flow-connections', String(t?.runtime?.broker?.websocket_connections ?? '—'));
}
async function loadSymbols(): Promise<void> {
  const result = await json<Catalog>(new URL(root + 'symbols/', location.origin));
  symbols = (result.symbols ?? []).filter(s => /^(NIFTY|BANKNIFTY|MIDCPNIFTY|FINNIFTY|SENSEX|BANKEX)(-SYN\+?)?$/.test(s.ticker) && /^(NSE|BSE|QNEXT):/.test(s.instrument_id));
  if (!symbols.length) return;
  const control = document.querySelector<HTMLSelectElement>('#flow-symbol');
  if (!control) return;
  if (!symbols.some(s => s.instrument_id === selected)) selected = symbols[0].instrument_id;
  control.replaceChildren(...symbols.map(s => new Option(s.ticker, s.instrument_id)));
  control.value = selected;
}
async function refresh(force = false): Promise<void> {
  if (inFlight || (!force && !active())) return;
  inFlight = true;
  try {
    if (diagnosticsOpen() && !symbols.length) {
      try { await loadSymbols(); catalogError = ''; } catch (e) { catalogError = (e as Error).message; }
    }
    const target = selected;
    const ticker = symbols.find(s => s.instrument_id === target)?.ticker ?? 'NIFTY-SYN+';
    const feedJob = readLiveFeed<FlowFeed>().then(value => {
      feed = value; lastFeed = Date.now(); error = '';
    }).catch(e => { error = (e as Error).message; feed = undefined; });
    let healthJob: Promise<void> = Promise.resolve();
    if (diagnosticsOpen() && (force || target !== lastHealthSymbol || Date.now() - lastHealth >= 15_000)) {
      const url = new URL(root + '5s-health/', location.origin);
      url.searchParams.set('symbol', ticker);
      healthJob = json<FlowHealthResponse>(url).then(value => {
        if (selected !== target) return;
        health = value; lastHealth = Date.now(); lastHealthSymbol = target; healthError = '';
      }).catch(e => { if (selected === target) { healthError = (e as Error).message; health = undefined; lastHealth = Date.now(); lastHealthSymbol = target; } });
    }
    let identityJob: Promise<void> = Promise.resolve();
    if (diagnosticsOpen() && (Date.now() - identityAttempt >= 60_000 || identityAttempt === 0)) {
      identityAttempt = Date.now();
      identityJob = Promise.allSettled([
        json<ReleaseManifest>(new URL('/qnext/qnext-release.json', location.origin)),
        certificationAPI.status(),
      ]).then(([manifest, status]) => {
        releaseManifest = manifest.status === 'fulfilled' ? manifest.value : undefined;
        opsStatus = status.status === 'fulfilled' ? status.value : undefined;
        identityAt = Date.now();
      });
    }
    let storageJob: Promise<void> = Promise.resolve();
    if (force || Date.now() - storageAttempt >= 60_000) {
      storageAttempt = Date.now();
      storageJob = Promise.allSettled([certificationAPI.storageHealth(), certificationAPI.storagePolicy()]).then(([inventory, policy]) => {
        storageHealth = inventory.status === 'fulfilled' ? inventory.value : undefined;
        storagePolicy = policy.status === 'fulfilled' ? policy.value : undefined;
      });
    }
    await Promise.all([feedJob, healthJob, identityJob, storageJob]);
  } finally { inFlight = false; render(); }
}
export function startSystemFlow(): void {
  if (initialized) return;
  const dashboard = document.getElementById('ops-dashboard-card');
  if (!dashboard?.querySelector('#flow-diagram')) return;
  initialized = true;
  dashboard.addEventListener('click', e => {
    if (!(e.target instanceof Element)) return;
    const button = e.target.closest<HTMLButtonElement>('[data-flow-route]');
    const route = button?.dataset.flowRoute;
    if (route) document.querySelector<HTMLButtonElement>('[data-ops-nav="' + route + '"]')?.click();
  });
  document.querySelector('#flow-advanced')?.addEventListener('toggle', () => { if (active() && diagnosticsOpen()) void refresh(true); });
  document.querySelector('#flow-refresh')?.addEventListener('click', () => void refresh(true));
  document.querySelector<HTMLSelectElement>('#flow-symbol')?.addEventListener('change', event => {
    selected = (event.target as HTMLSelectElement).value;
    healthError = ''; render(); void refresh(true);
  });
  document.addEventListener('visibilitychange', () => { if (active()) void refresh(); });
  document.addEventListener('click', () => { if (active() && Date.now() - lastFeed > 5_000) void refresh(); });
  window.setInterval(() => void refresh(), 5_000);
  if (active()) void refresh();
}
