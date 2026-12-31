import { readBrowserReceipt } from '../../shared/browser-receipt';
import { pollPage } from './page-polling';
import { supportsFiveSecondHealth, type CandleHealthInstrument } from './candle-health-catalog';
import { readLiveFeed } from './live-feed-snapshot';
import { readReleaseIdentity } from './release-identity';
import { buildFlow, type FlowFeed, type FlowHealthResponse, type FlowNode } from './system-flow-model';
import { OpsAPI, type OpsStatus } from './api';
import { buildCertification, certificationSummary, primaryCertificationRows, type ReleaseManifest } from './live-certification-model';
import './system-flow-dashboard.css';
import { universalOverviewMarkup, renderUniversalOverview } from './universal-overview';

const esc = (value: unknown): string => String(value ?? '—').replace(/&/g, '&amp;')
  .replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#039;');
const root = '/qnext/api/v1/';
type Catalog = { symbols?: CandleHealthInstrument[] };
let catalogAt = 0;
let selected = 'QNEXT:NIFTY-SYN+';
let symbols: NonNullable<Catalog['symbols']> = [];
let registeredCatalog: Catalog['symbols'];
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
const certificationAPI = new OpsAPI({ base: window.__QNEXT_OPS_CONFIG__?.apiBase });

export function systemFlowMarkup(): string {
  return `<section id="ops-dashboard-card" class="ops-dashboard ops-control-room" data-ops-view="dashboard">
    ${universalOverviewMarkup()}
    <header class="flow-heading">
      <div><h2 tabindex="-1">Market · Candle integrity</h2><p>Select an instrument to inspect 5s coverage and current incidents.</p></div>
      <button type="button" id="flow-refresh" class="secondary">Refresh</button>
    </header>
    <div class="flow-toolbar">
      <label for="flow-symbol">Instrument<select id="flow-symbol" aria-label="Trace instrument"><option value="">Loading instruments…</option></select></label>
      <div><small>Instrument session</small><strong id="flow-session">Not observed</strong></div>
      <div><small>Accepted 5s finals</small><strong id="flow-persisted">—</strong></div>
      <div><small>Missing / degraded</small><strong id="flow-gaps">—</strong></div>
    </div>
    <div class="flow-incident" id="flow-incident" role="status">Waiting for runtime telemetry.</div>
    <section id="flow-operational" class="flow-certification" aria-label="Operational evidence">
      <p id="flow-cert-summary" class="flow-incident" role="status" data-state="unknown">Waiting for evidence.</p>
      <div class="flow-sideband flow-cert-rows" id="flow-cert-primary"></div>
      <div class="flow-links">
        <button type="button" id="flow-open-runtime" data-flow-route="runtime" hidden>Inspect runtime / restart</button>
        <button type="button" id="flow-open-calendar" data-flow-route="sessions" hidden>Review calendar renewal</button>
        <button type="button" id="flow-open-repair" data-flow-route="candles" hidden>Inspect history / recovery</button>
      </div>
    </section>
    <details id="flow-advanced" class="storage-advanced"><summary>Detailed diagnostics &amp; processing flow</summary>
    <div class="flow-toolbar">
      <div><small>Transport ownership</small><strong id="flow-mode">Checking</strong></div>
      <div><small>Telemetry sample</small><strong id="flow-sample">Not observed</strong></div>
      <div><small>Loaded market policy</small><strong id="flow-policy">Not observed</strong></div>
      <div><small>SYN+ candle authority</small><strong id="flow-canonical">Not observed</strong></div>
      <div hidden><small>Optional recording</small><strong id="flow-research-writes">Not observed</strong></div>
    </div>
    <section class="flow-certification" aria-label="Live acceptance evidence">
      <h3>Live acceptance · selected instrument</h3>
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
      <div><small>SYN+ ingestion queue</small><strong id="flow-queue">—</strong></div>
      <div><small>Upstox sockets</small><strong id="flow-upstox-sockets">—</strong></div>
      <div><small>Browser connections</small><strong id="flow-connections">—</strong></div>
    </div>
    <p class="flow-note">Feed sample: 5 seconds · persisted health: 15 seconds · updates pause when this page is hidden.
      Candle formation feeds persistence and chart publishing independently. Green means an observed signal, not a guarantee of end-to-end integrity. Historical gaps and current flow are separate.
      Browser chart receipt and uninstrumented layers remain unknown.</p>
    <div class="flow-links">
      <button type="button" data-flow-route="market">Market &amp; symbol health</button>
      <button type="button" data-flow-route="synthetic">Synthetic health</button>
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

export function selectFlowPage(view: string): void {
  const host = document.getElementById('ops-dashboard-card');
  if (!host || (view !== 'dashboard' && view !== 'pipeline')) return;
  host.dataset.opsView = view;
  host.querySelector<HTMLElement>('.universal-overview')!.hidden = view === 'pipeline';
  const details = host.querySelector<HTMLDetailsElement>('#flow-advanced')!;
  details.hidden = view !== 'pipeline';
  // Detailed evidence is opt-in; preserve the operator's disclosure choice.
  host.querySelector<HTMLElement>('.flow-heading')!.hidden = view !== 'pipeline';
  host.querySelector<HTMLElement>('.flow-toolbar')!.hidden = view !== 'pipeline';
  document.getElementById('flow-incident')!.hidden = view !== 'pipeline';
  const links = host.querySelector<HTMLElement>('.ops-task-links');
  if (links) links.hidden = true;
}

function active(): boolean {
  return document.visibilityState === 'visible' && ['dashboard','pipeline'].includes(document.body.dataset.opsView ?? '');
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
function render(): void {
  const now = Date.now();
  const liveFeed = !error && now - lastFeed <= 15_000 ? feed : undefined;
  const persisted = !healthError && now - lastHealth <= 30_000 && lastHealthSymbol === selected
    ? health?.symbols.find(s => s.instrument_id === selected) : undefined;
  const nodes = buildFlow(liveFeed, persisted, selected, now, readBrowserReceipt(selected, '5s', now));
  const pipeline = document.body.dataset.opsView === 'pipeline';
  const advanced = pipeline && Boolean(document.querySelector<HTMLDetailsElement>('#flow-advanced')?.open);
  if (advanced) nodes.forEach(applyNode);
  const certification = buildCertification({ now, symbol: selected, feed: liveFeed,
    health: persisted, healthGeneratedAt: health?.generated_at_ms, status: opsStatus,
    manifest: releaseManifest, identityAt, flowNodes: nodes });
  const summary = certificationSummary(certification);
  set('flow-cert-summary', summary.detail);
  const certSummary = document.getElementById('flow-cert-summary');
  if (certSummary) certSummary.dataset.state = summary.state;
  const primary = pipeline ? primaryCertificationRows(certification) : certification.filter(row => ['identity','core','calendar','queue','retention','omission','cache','optional'].includes(row.id) && (row.state === 'fault' || row.state === 'degraded'));
  document.getElementById('flow-operational')!.hidden = !pipeline && primary.length === 0;
  if (!pipeline) set('flow-cert-summary', primary.length + ' operational issue(s) · open Data pipeline for full evidence');
  const renderRows = (id: string, rows: typeof certification) => {
    const certRows = document.getElementById(id);
    if (!certRows) return;
    const ids = new Set(rows.map(row => row.id));
    for (const item of Array.from(certRows.children)) if (!ids.has((item as HTMLElement).dataset.certId ?? '')) item.remove();
    for (const row of rows) {
      let item = certRows.querySelector<HTMLElement>('[data-cert-id="' + row.id + '"]');
      if (!item) {
        item = document.createElement('div');
        item.dataset.certId = row.id;
        item.append(document.createElement('small'), document.createElement('strong'), document.createElement('small'));
        certRows.append(item);
      }
      if (item.dataset.state !== row.state) item.dataset.state = row.state;
      const values = [row.title, row.state.toUpperCase(), row.detail];
      Array.from(item.children).forEach((child, index) => {
        if (child.textContent !== values[index]) child.textContent = values[index];
      });
    }
  };
  renderRows('flow-cert-primary', primary);
  if (advanced) renderRows('flow-cert-rows', certification.filter(row => !primary.some(item => item.id === row.id)));
  for (const [id, keys] of [['flow-open-runtime', ['identity','core']], ['flow-open-calendar', ['calendar']], ['flow-open-repair', ['storage5s']]] as const) {
    const button = document.getElementById(id);
    if (button) button.hidden = !primary.some(row => (keys as readonly string[]).includes(row.id) && (row.state === 'fault' || row.state === 'degraded'));
  }
  const fault = nodes.find(n => n.state === 'fault');
  const degraded = nodes.find(n => n.state === 'degraded');
  const waiting = nodes.find(n => n.state === 'waiting');
  const unknown = nodes.find(n => n.state === 'unknown');
  const issue = fault ?? degraded ?? waiting ?? unknown;
  const missingWorker = selected.endsWith('-SYN+') && Boolean(liveFeed?.telemetry?.system_flow?.upstox) && !liveFeed?.telemetry?.system_flow?.shared_research;
  const certIssue = certification.find(row => row.state === 'fault') ?? certification.find(row => row.state === 'degraded');
  set('flow-incident', error ? 'Feed telemetry unavailable: ' + error : healthError ? 'Persisted health unavailable: ' + healthError :
    catalogError ? 'Symbol catalog unavailable: ' + catalogError :
    missingWorker ? 'Shared SYN+ worker not observed — inspect deployment mode and Market Core startup before candle storage.' :
    certIssue ? certIssue.title + ' · ' + certIssue.detail :
    issue ? 'Inspect ' + issue.title + ' · ' + issue.detail : 'All measured stages reporting');
  const incident = document.getElementById('flow-incident');
  if (incident) incident.dataset.state = error || healthError || catalogError || missingWorker ? 'fault' : certIssue?.state ?? issue?.state ?? 'live';
  if (!pipeline) renderUniversalOverview(liveFeed, opsStatus, identityAt, now, registeredCatalog, lastFeed);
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
  const optional = r?.optional_recording_lane;
  set('flow-research-writes', optional?.failed ? 'Optional recorder HALTED · ' + (optional.discarded ?? 0) + ' discarded' :
    optional?.closed ? 'Optional recorder stopped' :
    optional && r?.optional_recording_active === true ? 'Optional FIFO active · ' + (optional.queued ?? 0) + '/' + (optional.capacity ?? '—') + ' queued' :
    r?.optional_recording_active === false ? 'Optional recording off' :
    r?.parallel_boundary_writes === true ? 'Parallel recording reported; isolation unverified' :
    r?.parallel_boundary_writes === false ? 'Serial recording reported' : 'Not reported');
  const instrument = symbols.find(s => s.instrument_id === selected);
  const sessionEnd = persisted?.session_end_ms;
  const close = sessionEnd ? new Date(sessionEnd).toISOString().slice(11, 16) + ' UTC' : '';
  set('flow-session', persisted ? (persisted.session_state ?? persisted.status) + (close ? ' · ' + close + ' end' : '') :
    instrument?.calendar_id ? instrument.calendar_id + ' · unverified' : 'Not reported');
  set('flow-persisted', persisted ? persisted.present + ' / ' + persisted.expected : '—');
  set('flow-gaps', persisted ? persisted.missing + ' / ' + persisted.degraded : '—');
  set('flow-queue', r ? (r.queued ?? '—') + ' / ' + (r.capacity ?? '—') + ' · ' + (r.total_dropped ?? r.dropped ?? 0) + ' dropped' : '—');
  set('flow-connections', String(t?.runtime?.broker?.websocket_connections ?? '—'));
}
async function loadSymbols(): Promise<void> {
  const result = await json<Catalog>(new URL(root + 'symbols/', location.origin));
  registeredCatalog = Array.isArray(result.symbols) ? result.symbols : undefined;
  symbols = (registeredCatalog ?? []).filter(supportsFiveSecondHealth);
  catalogAt = Date.now();
  const control = document.querySelector<HTMLSelectElement>('#flow-symbol');
  if (!control) return;
  if (!symbols.some(s => s.instrument_id === selected)) selected = symbols[0]?.instrument_id ?? '';
  const options = symbols.length ? symbols.map(s => ({label:s.ticker + ' · ' + s.instrument_id,value:s.instrument_id})) : [{label:'No eligible instruments',value:''}];
  if (control.options.length !== options.length || options.some((option, i) => control.options[i]?.value !== option.value || control.options[i]?.text !== option.label)) {
    control.replaceChildren(...options.map(option => new Option(option.label, option.value)));
  }
  control.disabled = !symbols.length;
  control.value = selected;
}
async function refresh(force = false): Promise<void> {
  if (inFlight || (!force && !active())) return;
  inFlight = true;
  try {
    if (force || !catalogAt || Date.now() - catalogAt >= 60_000) {
      try { await loadSymbols(); catalogError = ''; } catch (e) { catalogError = (e as Error).message; }
    }
    const target = selected;
    const feedJob = readLiveFeed<FlowFeed>().then(value => {
      feed = value; lastFeed = Date.now(); error = '';
    }).catch(e => { error = (e as Error).message; feed = undefined; });
    let healthJob: Promise<void> = Promise.resolve();
    if (document.body.dataset.opsView === 'pipeline' && symbols.some(s => s.instrument_id === target) && (force || target !== lastHealthSymbol || Date.now() - lastHealth >= 15_000)) {
      const url = new URL(root + '5s-health/', location.origin);
      url.searchParams.set('instrument_id', target);
      healthJob = json<FlowHealthResponse>(url).then(value => {
        if (selected !== target) return;
        health = value; lastHealth = Date.now(); lastHealthSymbol = target; healthError = '';
      }).catch(e => { if (selected === target) { healthError = (e as Error).message; health = undefined; lastHealth = Date.now(); lastHealthSymbol = target; } });
    }
    let identityJob: Promise<void> = Promise.resolve();
    if (force || Date.now() - identityAttempt >= 60_000 || identityAttempt === 0) {
      identityAttempt = Date.now();
      identityJob = Promise.allSettled([
        readReleaseIdentity(force),
        certificationAPI.status(),
      ]).then(([manifest, status]) => {
        releaseManifest = manifest.status === 'fulfilled' ? manifest.value : undefined;
        opsStatus = status.status === 'fulfilled' ? status.value : undefined;
        identityAt = Date.now();
      });
    }
    await Promise.all([feedJob, healthJob, identityJob]);
  } finally { inFlight = false; if (active()) render(); }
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
  document.querySelector('#flow-refresh')?.addEventListener('click', () => void refresh(true));
  document.querySelector<HTMLSelectElement>('#flow-symbol')?.addEventListener('change', event => {
    selected = (event.target as HTMLSelectElement).value;
    healthError = ''; render(); void refresh(true);
  });
  document.querySelector('#flow-advanced')?.addEventListener('toggle', () => { if (active()) render(); });
  pollPage('dashboard', 5000, refresh);
  pollPage('pipeline', 5000, refresh);
}
