import { readLiveFeed } from './live-feed-snapshot';
import { buildFlow, describeMissingRanges, type FlowFeed, type FlowHealthResponse, type FlowNode, type LocalChartDelivery } from './system-flow-model';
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
const localDeliveries = new Map<string, LocalChartDelivery>();
let localDeliveryChannel: BroadcastChannel | undefined;

export function systemFlowMarkup(): string {
  return `<section id="ops-dashboard-card" class="ops-dashboard ops-control-room" data-ops-view="dashboard">
    <header class="flow-heading">
      <div><p class="eyebrow">QNeXT / Operations</p><h2 tabindex="-1">Live system flow</h2>
      <p>Trace a market symbol from the provider to persisted candles and chart delivery.</p></div>
      <button type="button" id="flow-refresh" class="secondary">Refresh</button>
    </header>
    <div class="flow-toolbar">
      <label for="flow-symbol">Instrument<select id="flow-symbol" aria-label="Trace instrument"><option value="QNEXT:NIFTY-SYN+">NIFTY-SYN+</option></select></label>
      <div><small>Transport ownership</small><strong id="flow-mode">Checking</strong></div>
      <div><small>Telemetry sample</small><strong id="flow-sample">Not observed</strong></div>
      <div><small>Market session (IST)</small><strong id="flow-session">Not observed</strong></div>
      <div><small>Loaded market policy</small><strong id="flow-policy">Not observed</strong></div>
      <div><small>SYN+ candle authority</small><strong id="flow-canonical">Not observed</strong></div>
      <div><small>Research persistence</small><strong id="flow-research-writes">Not observed</strong></div>
    </div>
    <div class="flow-incident" id="flow-incident" role="status">Waiting for runtime telemetry.</div>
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
      <div><small>Persisted 5s</small><strong id="flow-persisted">—</strong></div>
      <div><small>Missing / degraded</small><strong id="flow-gaps">—</strong></div>
      <div><small>Missing 5s ranges (IST)</small><strong id="flow-gap-ranges">—</strong></div>
      <div><small>Research queue</small><strong id="flow-queue">—</strong></div>
      <div><small>Upstox sockets</small><strong id="flow-upstox-sockets">—</strong></div>
      <div><small>Browser connections</small><strong id="flow-connections">—</strong></div>
    </div>
    <p class="flow-note">Feed sample: 5 seconds · persisted health: 15 seconds · updates pause when this page is hidden.
      Candle formation feeds persistence and chart publishing independently. Green means an observed signal, not a guarantee of end-to-end integrity. Historical gaps and current flow are separate.
      Browser receipt requires a matching 5s chart open in the same browser. Next-frame timing is not screen paint evidence.</p>
    <div class="flow-links">
      <button type="button" data-flow-route="market">Market &amp; symbol health</button>
      <button type="button" data-flow-route="synthetic">Synthetic research</button>
      <button type="button" data-flow-route="candles">Candles &amp; repair</button>
      <button type="button" data-flow-route="diagnostics">Logs &amp; diagnostics</button>
      <button type="button" data-flow-route="storage">Storage &amp; retention</button>
      <button type="button" data-flow-route="runtime">Services</button>
      <button type="button" data-flow-route="releases">Deploy &amp; rollback</button>
    </div>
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
function render(): void {
  const now = Date.now();
  const liveFeed = !error && now - lastFeed <= 15_000 ? feed : undefined;
  const persisted = !healthError && now - lastHealth <= 30_000 && lastHealthSymbol === selected
    ? health?.symbols.find(s => s.instrument_id === selected) : undefined;
  const nodes = buildFlow(liveFeed, persisted, selected, now, localDeliveries.get(selected));
  nodes.forEach(applyNode);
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
  set('flow-gap-ranges', describeMissingRanges(persisted));
  set('flow-queue', r ? (r.queued ?? '—') + ' / ' + (r.capacity ?? '—') + ' · ' + (r.total_dropped ?? r.dropped ?? 0) + ' dropped' : '—');
  set('flow-connections', String(t?.runtime?.broker?.websocket_connections ?? '—'));
}
async function loadSymbols(): Promise<void> {
  const result = await json<Catalog>(new URL(root + 'symbols/', location.origin));
  symbols = (result.symbols ?? []).filter(s => s.synthetic || String(s.type).toLowerCase().includes('index') || s.ticker.includes('SYN'));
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
    if (!symbols.length) {
      try { await loadSymbols(); catalogError = ''; } catch (e) { catalogError = (e as Error).message; }
    }
    const target = selected;
    const ticker = symbols.find(s => s.instrument_id === target)?.ticker ?? 'NIFTY-SYN+';
    const feedJob = readLiveFeed<FlowFeed>().then(value => {
      feed = value; lastFeed = Date.now(); error = '';
    }).catch(e => { error = (e as Error).message; feed = undefined; });
    let healthJob: Promise<void> = Promise.resolve();
    if (force || target !== lastHealthSymbol || Date.now() - lastHealth >= 15_000) {
      const url = new URL(root + '5s-health/', location.origin);
      url.searchParams.set('symbol', ticker);
      healthJob = json<FlowHealthResponse>(url).then(value => {
        if (selected !== target) return;
        health = value; lastHealth = Date.now(); lastHealthSymbol = target; healthError = '';
      }).catch(e => { if (selected === target) { healthError = (e as Error).message; health = undefined; lastHealth = Date.now(); lastHealthSymbol = target; } });
    }
    await Promise.all([feedJob, healthJob]);
  } finally { inFlight = false; render(); }
}
export function startSystemFlow(): void {
  if (initialized) return;
  const dashboard = document.getElementById('ops-dashboard-card');
  if (!dashboard?.querySelector('#flow-diagram')) return;
  initialized = true;
  if (typeof BroadcastChannel === 'function') {
    try {
      localDeliveryChannel = new BroadcastChannel('qnext-local-chart-delivery-v1');
      localDeliveryChannel.onmessage = event => {
        const value = event.data as LocalChartDelivery | null;
        const now = Date.now();
        if (!value || typeof value.instrument_id !== 'string' || value.instrument_id.length > 128 ||
            value.timeframe !== '5s' || !Number.isFinite(value.received_at_ms) ||
            value.received_at_ms > now || now - value.received_at_ms > 15000) return;
        const validMetric = (metric: LocalChartDelivery['dispatch']) => metric &&
          Number.isFinite(metric.samples) && metric.samples >= 0 && Number.isFinite(metric.p95_us) && metric.p95_us >= 0;
        if (localDeliveries.size >= 64 && !localDeliveries.has(value.instrument_id)) {
          const oldest = localDeliveries.keys().next().value;
          if (oldest !== undefined) localDeliveries.delete(oldest);
        }
        localDeliveries.set(value.instrument_id, {
          instrument_id: value.instrument_id, timeframe: value.timeframe, received_at_ms: value.received_at_ms,
          dispatch: validMetric(value.dispatch) ? value.dispatch : undefined,
          frame_opportunity: validMetric(value.frame_opportunity) ? value.frame_opportunity : undefined,
        });
        if (active() && selected === value.instrument_id) render();
      };
    } catch { /* Browser diagnostics are optional. */ }
  }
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
  document.addEventListener('visibilitychange', () => { if (active()) void refresh(); });
  document.addEventListener('click', () => { if (active() && Date.now() - lastFeed > 5_000) void refresh(); });
  window.setInterval(() => void refresh(), 5_000);
  if (active()) void refresh();
}
