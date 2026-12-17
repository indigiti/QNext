import { pollPage } from './page-polling';
import { OpsAPI, type FeedStatusBody, type FeedStatusResponse } from './api';

type SynPlusRuntime = {
  mode?: string;
  authority?: boolean;
  chart_visible?: boolean;
  instrument_id?: string;
  version?: string;
  snapshot_at_ms?: number;
  source_current_ts_ms?: number;
  received_at_ms?: number;
  expiry?: string;
  atm?: number;
  spot?: number;
  value?: number;
  basis_to_spot?: number;
  quality?: string;
  valid_candidates?: number;
  rejected_candidates?: number;
  microprice_legs?: number;
  mid_legs?: number;
  ltp_legs?: number;
  median_absolute_deviation?: number;
  chart_timeframes?: string[];
};

type SynPlusFeedBody = FeedStatusBody & {
  telemetry: FeedStatusBody['telemetry'] & {
    synthetics?: Record<string, SynPlusRuntime>;
  };
};

function opsAPI() {
  return new OpsAPI({
    base: window.__QNEXT_OPS_CONFIG__?.apiBase,
  });
}

function escapeHTML(value: unknown) {
  return String(value ?? '—')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#039;');
}

function price(value?: number) {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—';
  return value.toLocaleString(undefined, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });
}

function percent(value?: number) {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—';
  return `${(value * 100).toFixed(2)}%`;
}

function signed(value?: number) {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—';
  return `${value >= 0 ? '+' : ''}${price(value)}`;
}

function ageLabel(atMS?: number) {
  if (!atMS || atMS <= 0) return 'never';
  const age = Math.max(0, Date.now() - atMS);
  if (age < 1000) return '<1s ago';
  if (age < 60_000) return `${Math.floor(age / 1000)}s ago`;
  if (age < 3_600_000) return `${Math.floor(age / 60_000)}m ago`;
  return `${Math.floor(age / 3_600_000)}h ago`;
}

function badge(ok: boolean, label: string) {
  return `<span class="badge ${ok ? 'good' : 'bad'}">${escapeHTML(label)}</span>`;
}

function ensurePanel() {
  let panel = document.querySelector<HTMLElement>('#syn-plus-status-card');
  if (panel) return panel;

  const feedCard = document.querySelector<HTMLElement>('#feed-status-card');
  if (!feedCard) return null;

  panel = document.createElement('section');
  panel.id = 'syn-plus-status-card';
  panel.className = 'card span-3';
  panel.innerHTML = `
    <div class="card-head">
      <div>
        <p class="eyebrow">Synthetic engine</p>
        <h2>NIFTY-SYN+</h2>
        <p class="muted">NIFTY synthetic formation and live candle health.</p>
      </div>
      <button id="refresh-syn-plus" class="secondary">Refresh SYN+</button>
    </div>
    <div id="syn-plus-summary" class="status-grid"></div>
    <details id="syn-plus-technical" class="storage-advanced"><summary>Formation details and runtime diagnostics</summary>
      <div id="syn-plus-quality" class="feed-provider-grid"></div>
      <div id="syn-plus-diagnostics" class="feed-provider-card" aria-live="polite">Open to inspect runtime diagnostics.</div>
    </details>

  `;
  feedCard.insertAdjacentElement('afterend', panel);
  panel.querySelector<HTMLButtonElement>('#refresh-syn-plus')?.addEventListener('click', () => {
    void loadAll(true);
  });
  panel.querySelector<HTMLDetailsElement>('#syn-plus-technical')?.addEventListener('toggle', event => {
    if ((event.currentTarget as HTMLDetailsElement).open && document.body.dataset.opsView === 'synthetic') void loadAll(true);
  });
  return panel;
}

function findRuntime(body: SynPlusFeedBody) {
  const synthetics = body.telemetry?.synthetics ?? {};
  const exact = synthetics['QNEXT:NIFTY-SYN+'];
  if (exact) return ['QNEXT:NIFTY-SYN+', exact] as const;
  return Object.entries(synthetics).find(([, runtime]) =>
    runtime?.mode === 'SHADOW' && runtime?.chart_visible === true,
  );
}

function renderFeed(response: FeedStatusResponse) {
  const panel = ensurePanel();
  if (!panel) return;
  const summary = panel.querySelector<HTMLDivElement>('#syn-plus-summary')!;
  const quality = panel.querySelector<HTMLDivElement>('#syn-plus-quality')!;

  if (!response.ok || !response.body) {
    summary.innerHTML = `
      <div><span>Status</span>${badge(false, 'UNAVAILABLE')}</div>
      <div><span>Reason</span><strong>${escapeHTML(response.error ?? 'Feed status unavailable')}</strong></div>
    `;
    quality.innerHTML = '';
    return;
  }

  const body = response.body as SynPlusFeedBody;
  const found = findRuntime(body);
  if (!found) {
    summary.innerHTML = `
      <div><span>Mode</span>${badge(true, 'SHADOW')}</div>
      <div><span>Status</span>${badge(false, 'WAITING')}</div>
      <div><span>Authority</span><strong>NO</strong></div>
      <div><span>Chart</span><strong>VISIBLE / AWAITING DATA</strong></div>
    `;
    quality.innerHTML = '';
    return;
  }

  const [instrumentID, runtime] = found;
  const instrument = body.telemetry.instruments?.[instrumentID];
  const lastEvent = Math.max(
    runtime.received_at_ms ?? 0,
    runtime.snapshot_at_ms ?? 0,
    instrument?.last_event_time_ms ?? 0,
  );
  const live = lastEvent > 0 && Date.now() - lastEvent <= 30_000;
  const good = runtime.quality === 'GOOD';

  summary.innerHTML = `
    <div><span>Mode</span>${badge(true, escapeHTML(runtime.mode ?? 'SHADOW'))}</div>
    <div><span>Status</span>${badge(live && good, live ? (runtime.quality ?? 'LIVE') : 'STALE')}</div>
    <div><span>Authority</span><strong>${runtime.authority ? 'YES' : 'NO — SHADOW ONLY'}</strong></div>
    <div><span>Chart</span><strong>${runtime.chart_visible ? 'VISIBLE' : 'HIDDEN'}</strong></div>
    <div><span>Value</span><strong class="feed-price">${price(runtime.value ?? instrument?.price)}</strong></div>
    <div><span>Last update</span><strong>${ageLabel(lastEvent)}</strong></div>
    <div><span>Spot</span><strong>${price(runtime.spot)}</strong></div>
    <div><span>Basis to spot</span><strong>${price(runtime.basis_to_spot)}</strong></div>
    <div><span>ATM</span><strong>${price(runtime.atm)}</strong></div>
    <div><span>Expiry</span><strong>${escapeHTML(runtime.expiry)}</strong></div>
  `;

  if (!panel.querySelector<HTMLDetailsElement>('#syn-plus-technical')?.open) return;
  quality.innerHTML = `
    <div class="feed-provider-card">
      <div class="line"><strong>CANDIDATE QUALITY</strong>${badge(good, runtime.quality ?? 'WAITING')}</div>
      <div class="feed-kv"><span>Valid / rejected</span><strong>${runtime.valid_candidates ?? 0} / ${runtime.rejected_candidates ?? 0}</strong></div>
      <div class="feed-kv"><span>Median abs deviation</span><strong>${price(runtime.median_absolute_deviation)}</strong></div>
      <div class="feed-kv"><span>Snapshot</span><strong>${ageLabel(runtime.snapshot_at_ms)}</strong></div>
    </div>
    <div class="feed-provider-card">
      <div class="line"><strong>FAIR PRICE SOURCES</strong></div>
      <div class="feed-kv"><span>Microprice legs</span><strong>${runtime.microprice_legs ?? 0}</strong></div>
      <div class="feed-kv"><span>Mid legs</span><strong>${runtime.mid_legs ?? 0}</strong></div>
      <div class="feed-kv"><span>LTP legs</span><strong>${runtime.ltp_legs ?? 0}</strong></div>
    </div>
    <div class="feed-provider-card">
      <div class="line"><strong>CHART OUTPUT</strong>${badge(runtime.chart_visible === true, runtime.chart_visible ? 'VISIBLE' : 'HIDDEN')}</div>
      <div class="feed-kv"><span>Timeframes</span><strong>${escapeHTML(runtime.chart_timeframes?.join(', ') || '—')}</strong></div>
      <div class="feed-kv"><span>Provider</span><strong>${escapeHTML(instrument?.provider ?? 'qnext-syn-plus-shadow')}</strong></div>
      <div class="feed-kv"><span>Engine version</span><strong>${escapeHTML(runtime.version)}</strong></div>
    </div>
  `;
}

async function loadFeed() {
  try {
    renderFeed(await opsAPI().feedStatus());
  } catch (error) {
    renderFeed({ ok: false, error: (error as Error).message });
  }
}

type RuntimeDiagnostic = {
  process?: string;
  transport_mode_marker?: 'SHARED' | 'LEGACY' | 'UNKNOWN';
  pid?: number | null;
  log_readable?: boolean;
  log_age_seconds?: number | null;
  events?: { stage: string; code: string; logged_at?: string | null; valid?: number; rejected?: number }[];
};

let diagnosticsPending = false;
let diagnosticsCheckedAt = 0;

async function loadDiagnostics(force = false) {
  const output = ensurePanel()?.querySelector<HTMLElement>('#syn-plus-diagnostics');
  if (!output || diagnosticsPending || (!force && Date.now() - diagnosticsCheckedAt < 15_000)) return;
  diagnosticsPending = true;
  diagnosticsCheckedAt = Date.now();
  try {
    const data = await opsAPI().request<RuntimeDiagnostic>('/syn-plus-diagnostics');
    const events = (data.events ?? []).slice(-12).reverse();
    output.innerHTML = `
      <div class="line"><strong>SYN+ RUNTIME DIAGNOSTICS</strong>${badge(data.process === 'RUNNING', data.process ?? 'UNKNOWN')}</div>
      <div class="feed-kv"><span>Deployment transport marker</span><strong>${escapeHTML(data.transport_mode_marker ?? 'UNKNOWN')}</strong></div>
      <p class="muted">${data.transport_mode_marker === 'SHARED' ? 'SYN+ uses the shared Market Core worker; verify live health on Dashboard. Older collector failures are historical.' : 'Legacy or unverified transport; check the deployment configuration.'}</p>
      <div class="feed-kv"><span>Collector PID</span><strong>${escapeHTML(data.pid ?? 'Not observed')}</strong></div>
      <div class="feed-kv"><span>Collector log</span><strong>${data.log_readable ? 'READABLE' : 'NOT AVAILABLE'}</strong></div>
      <div class="feed-kv"><span>Last log activity</span><strong>${data.log_age_seconds == null ? 'Unknown' : escapeHTML(data.log_age_seconds + 's ago')}</strong></div>
      <p class="muted">Recent events (newest first; timestamps use server log time). Historical events are not proof of current feed health.</p>
      ${events.length ? events.map(event => `<div class="feed-kv"><span>${escapeHTML(event.logged_at ?? '—')} · ${escapeHTML(event.stage)}</span><strong>${escapeHTML(event.code)}${event.valid == null ? '' : ` · ${escapeHTML(event.valid)} valid / ${escapeHTML(event.rejected)} rejected`}</strong></div>`).join('') : '<p class="muted">No recognized collector events. Check the supervisor, permissions and service configuration.</p>'}
    `;
  } catch (error) {
    output.textContent = `SYN+ diagnostics unavailable: ${(error as Error).message}`;
  } finally {
    diagnosticsPending = false;
  }
}

async function loadAll(forceDiagnostics = false) {
  const advanced = document.querySelector<HTMLDetailsElement>('#syn-plus-technical')?.open;
  await Promise.all([loadFeed(), advanced ? loadDiagnostics(forceDiagnostics) : Promise.resolve()]);
}

function start() {
  if (!ensurePanel()) return;
  pollPage('synthetic', 5000, loadAll);
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', start, { once: true });
} else {
  start();
}
