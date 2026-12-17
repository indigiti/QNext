import { buildFlow, type FlowFeed, type FlowHealth, type FlowState, type FlowNode } from './system-flow-model';
import type { OpsStatus } from './api';

export type ReleaseManifest = { schema?: string; commit?: string; version?: string; component_identity?: { market_core?: { source_commit?: string } } };
export type CertificationRow = { id: string; title: string; state: FlowState; detail: string };
export type CertificationInput = {
  now: number;
  symbol: string;
  feed?: FlowFeed;
  health?: FlowHealth;
  healthGeneratedAt?: number;
  status?: OpsStatus;
  manifest?: ReleaseManifest;
  identityAt?: number;
  flowNodes?: FlowNode[];
};

const valid = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v) && v >= 0;
const fresh = (at: unknown, now: number, limit: number): at is number =>
  valid(at) && at > 0 && at <= now + 5_000 && now - at <= limit;
const sha = (v: unknown): v is string => typeof v === 'string' && /^[a-f0-9]{40}$/.test(v);

function sessionState(h: FlowHealth | undefined, now: number): FlowState {
  if (!h || h.status === 'NO_CALENDAR') return 'unknown';
  if (h.status === 'CLOSED' || h.session_state === 'CLOSED' || h.session_state === 'BREAK') return 'closed';
  if (!valid(h.session_start_ms) || !valid(h.session_end_ms) || h.session_start_ms >= h.session_end_ms) return 'unknown';
  if (now < h.session_start_ms) return 'waiting';
  if (now >= h.session_end_ms) return 'closed';
  if (h.status === 'WAITING' || h.session_state === 'WAITING') return 'waiting';
  return h.status === 'HEALTHY' || h.status === 'CHECK' ? 'live' : 'unknown';
}

export function coreIdentityEvidence(status?: OpsStatus, manifest?: ReleaseManifest): CertificationRow {
  const expected = manifest?.component_identity?.market_core?.source_commit;
  const body = status?.marketCore?.version?.body as { commit?: unknown } | undefined;
  const actual = status?.marketCore?.version?.ok === true ? body?.commit : undefined;
  const releaseValid = manifest?.schema === 'QNEXT.RELEASE/1' && sha(manifest.commit) &&
    manifest.version === manifest.commit.slice(0, 12);
  const id = 'identity', title = 'Release / Market Core identity';
  if (!releaseValid || !sha(expected) || !sha(actual)) return {id,title,state:'unknown',detail:'Release/component identity unavailable'};
  return {id,title,state:expected === actual ? 'live' : 'fault',
    detail:'Release ' + manifest.version + ' · core ' + actual.slice(0, 12) + (expected === actual ? ' matches manifest' : ' differs from manifest ' + expected.slice(0, 12) + '. Verify deployed binary and restart via System health.')};
}
export function buildCertification(input: CertificationInput): CertificationRow[] {
  const { now, symbol, feed } = input;
  const health = input.health?.instrument_id === symbol && fresh(input.healthGeneratedAt, now, 30_000) ? input.health : undefined;
  const session = sessionState(health, now);
  const rows: CertificationRow[] = [];
  const add = (id: string, title: string, state: FlowState, detail: string) => rows.push({ id, title, state, detail });
  const status = fresh(input.identityAt, now, 90_000) ? input.status : undefined;
  const manifest = fresh(input.identityAt, now, 90_000) ? input.manifest : undefined;
  rows.push(coreIdentityEvidence(status, manifest));
  const ready = status?.marketCore?.ready;
  const healthy = status?.marketCore?.health;
  add('core', 'Market Core readiness', !ready || !healthy ? 'unknown' :
    ready.ok === true && healthy.ok === true ? 'live' : 'fault',
    !ready || !healthy ? 'No recent status probe' : 'Health ' + (healthy.ok ? 'PASS' : 'FAIL') + ' · readiness ' + (ready.ok ? 'PASS' : 'FAIL'));
  add('session', 'Instrument session', session, session === 'unknown' ? 'Session evidence unavailable' :
    session === 'live' ? 'Regular session' : session === 'closed' ? (health?.session_state === 'BREAK' ? 'Scheduled session break' : 'Outside regular session') : 'Awaiting completed bucket');

  // Calendar coverage is an operational gate even outside the trading session.
  // Never interpret a missing segment or malformed expiry as certified.
  const calendars = feed?.telemetry?.system_flow?.market_session?.calendar_expiry;
  const indian = /^(NSE|BSE|QNEXT):/.test(symbol);
  const segments = indian ? ['NSE_EQ', 'NSE_FO', 'BSE_EQ', 'BSE_FO'] : health?.calendar_id ? [health.calendar_id] : [];
  const calendarRows = segments.map(id => calendars?.find(c => c.calendar_id === id));
  const calendarValid = calendarRows.length > 0 && calendarRows.every(c => c && Number.isInteger(c.days_remaining) &&
    typeof c.certified_until === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(c.certified_until) &&
    ['CERTIFIED', 'RENEWAL_DUE', 'WARNING', 'CRITICAL', 'EXPIRED'].includes(c.status ?? ''));
  const calendarState: FlowState = calendarRows.some(c => c?.status === 'EXPIRED' || (typeof c?.days_remaining === 'number' && c.days_remaining <= 0)) ? 'fault' :
    !calendarValid ? 'unknown' : calendarRows.some(c => c!.days_remaining! <= 30 || ['CRITICAL', 'WARNING'].includes(c!.status!)) ? 'degraded' : 'live';
  add('calendar', indian ? 'Indian exchange calendar coverage' : 'Instrument calendar coverage', calendarState, calendarRows.map((c, i) =>
    segments[i] + ': ' + (c?.certified_until ?? 'unverified') + (Number.isInteger(c?.days_remaining) ? ' (' + c!.days_remaining + 'd)' : '')).join(' · '));

  const nodes = input.flowNodes ?? buildFlow(feed, health, symbol, now);
  const node = (id: string) => nodes.find(n => n.id === id);
  const sessionGated = (state: FlowState): FlowState => session === 'live' ? state : session;
  const price = node('price');
  const wire = node('receive');
  add('price', 'Price observation', !feed ? 'unknown' : indian && feed.live_configured === false ? 'degraded' : sessionGated(price?.state ?? 'unknown'), price?.detail ?? 'No price evidence');
  add('transport', 'Provider frame ingestion', !feed ? 'unknown' : sessionGated(wire?.state ?? 'unknown'), wire?.detail ?? 'No frame evidence');

  // The health endpoint deduplicates revisions and counts unique finalized
  // slots. It cannot prove no duplicate physical records exist on disk.
  if (!health || ['UNAVAILABLE', 'NO_CALENDAR'].includes(health.status) || ![health.expected, health.present, health.missing, health.degraded].every(valid) ||
      health.present > health.expected || health.missing !== health.expected - health.present || health.degraded > health.present) {
    add('storage5s', '5s accepted final coverage', 'unknown', 'Valid coverage sample unavailable');
  } else {
    const coverageState = health.missing > 0 || health.degraded > 0 ? 'degraded' :
      session === 'live' && health.expected > 0 ? (fresh(health.last_5s_ms, now, 30_000) ? 'live' : 'fault') : session;
    add('storage5s', '5s accepted final coverage', coverageState,
      health.present + '/' + health.expected + ' final slots · ' + health.missing + ' missing · ' + health.degraded + ' degraded · not disk proof');
  }

  const audit = feed?.live_integrity;
  const minute = audit?.series_evidence?.[symbol + '|1m'];
  const auditComplete = audit?.enabled === true && audit.audit_dropped === 0 && audit.persist_errors === 0;
  add('publish1m', '1m final publication', !auditComplete || !valid(minute?.final_events) || minute.final_events === 0 ? 'unknown' :
    sessionGated(fresh(minute.last_final_open_ms, now, 150_000) ? 'live' : 'fault'),
    !auditComplete || !valid(minute?.final_events) ? 'No complete monitor evidence' :
      minute.final_events + ' final events since start; not a disk check');
  const alerts = Array.isArray(audit?.recent) ? audit.recent.filter(a => a.instrument_id === symbol &&
    ['SYN_FUTURES_VOLUME_LAG', 'VOLUME_REGRESSION', 'UNREVISIONED_FINAL', 'STALE_REVISION_PUBLISHED'].includes(a.kind ?? '') &&
    fresh(a.at_ms, now, 120_000)) : [];
  // Absence of a recent alert is not evidence of positive volume parity.
  add('volume', 'Volume / revision integrity', alerts.length ? 'degraded' : 'unknown',
    alerts.length ? alerts.length + ' recent observed integrity alert(s)' : auditComplete ?
      'Monitor present; volume parity unverified' : 'Monitor unavailable or incomplete');

  const storage = feed?.storage_runtime;
  add('retention', 'Permanent history policy', storage?.permanent_history_active === true ? 'live' : storage?.permanent_history_active === false ? 'fault' : 'unknown',
    storage?.permanent_history_active ? 'Protection loaded; 1s/5s/1m disk coverage separate' : 'Permanent protection not confirmed');
  add('omission', 'Canonical persistence', storage?.dependency_active && valid(storage.omitted_records) && storage.omitted_records > 0 ? 'live' :
    storage?.dependency_requested && !storage.dependency_active ? 'fault' : 'unknown',
    storage?.dependency_active ? (storage.omitted_records ?? '—') + ' omitted · ' + (storage.held_records ?? '—') + ' retained since startup' : 'Proof writer inactive or unverified');
  add('recovery', 'Independent recovery', storage?.independent_active ? 'unknown' : storage?.independent_requested ? 'fault' : 'unknown',
    storage?.independent_active ? 'Journal active; independent failure test required' : 'Independent device not active or unverified');
  const persistence = feed?.telemetry?.runtime?.history?.persistence;
  const timings = feed?.telemetry?.runtime?.history?.stage_timings;
  const activeStages = Object.entries(timings ?? {}).filter(([, stage]) => (stage.active ?? 0) > 0).map(([name]) => name);
  const completedStages = Object.entries(timings ?? {}).filter(([, stage]) => valid(stage.count) && stage.count > 0 && valid(stage.total_us))
    .map(([name, stage]) => ({ name, mean: stage.total_us! / stage.count! }))
    .sort((a, b) => b.mean - a.mean);
  const stageDetail = (activeStages.length ? ' · active stages: ' + activeStages.join(', ') : '') +
    (completedStages.length ? ' · slowest mean: ' + completedStages[0].name + ' ' + Math.round(completedStages[0].mean / 1000) + ' ms (store-wide)' : '');
  const completeQueue = valid(persistence?.pending) && valid(persistence?.queued) && valid(persistence?.capacity) &&
    persistence.capacity > 0 && valid(persistence?.flush_lag_ms);
  if (!completeQueue || !persistence) {
    add('queue', 'History persistence queue', 'unknown', 'Queue counters unavailable');
  } else {
    const issue = ((persistence.pending! > 0 || persistence.independent_admission) && Boolean(persistence.last_error)) ||
      (persistence.pending! > 0 && Math.max(persistence.flush_lag_ms!, persistence.oldest_pending_age_ms ?? 0) >= 30_000) || persistence.queued! >= Math.ceil(persistence.capacity! * 0.9);
    add('queue', 'History persistence queue', issue ? 'degraded' : 'live',
      persistence.pending + ' pending · ' + persistence.queued + '/' + persistence.capacity + ' queued · ' + persistence.flush_lag_ms + ' ms lag' + (valid(persistence.oldest_pending_age_ms) ? ' · ' + persistence.oldest_pending_age_ms + ' ms oldest final' : '') + (persistence.active ? ' · ' + (persistence.active.operation ?? 'write') + ' · ' + (persistence.active.instrument_id ?? 'unknown') + ' ' + (persistence.active.timeframe ?? '') + (valid(persistence.active.started_at_ms) ? ' · ' + Math.max(0, now - persistence.active.started_at_ms!) + ' ms active' : '') : '') + (valid(persistence.admission_rejected) ? ' · ' + persistence.admission_rejected + ' rejected' : '') + (valid(persistence.write_retries) ? ' · ' + persistence.write_retries + ' retries' : '') + stageDetail);
  }
  const cache = feed?.telemetry?.runtime?.history?.cache;
  add('cache', 'Current-day cache budget', typeof cache?.budget_exceeded !== 'boolean' ? 'unknown' :
    cache.budget_exceeded ? 'degraded' : 'live', typeof cache?.budget_exceeded !== 'boolean' ? 'Cache budget evidence unavailable' :
    (cache.bars ?? '—') + ' resident bars · ' + (cache.pinned_bars ?? '—') + ' pinned · ' + (cache.budget_exceeded ? 'budget exceeded' : 'within cache budget; not total RSS'));
  const optional = feed?.telemetry?.system_flow?.shared_research;
  const lane = optional?.optional_recording_lane;
  add('optional', 'Optional research recording', lane?.failed ? 'degraded' :
    optional?.optional_recording_active === false ? 'closed' : lane?.failed === false && !lane.closed && optional?.optional_recording_active === true ? 'live' : 'unknown',
    lane?.failed ? 'Halted · ' + (lane.error ?? 'recording failure') + ' · ' + (lane.discarded ?? '—') + ' discarded' :
    optional?.optional_recording_active === false ? 'Disabled or inactive; separate from mandatory SYN+ journal' :
    lane ? (lane.queued ?? '—') + '/' + (lane.capacity ?? '—') + ' queued; process-local optional data' : 'Independent optional lane not observed');
  const broker = feed?.telemetry?.runtime?.broker;
  const http = feed?.telemetry?.runtime?.http_bars;
  add('wss', 'WebSocket counters', 'unknown', valid(broker?.websocket_connections) && valid(broker?.websocket_write_errors) ?
    broker.websocket_connections + ' connected · ' + broker.websocket_write_errors + ' total write errors; interval needed' : 'Counters unavailable');
  add('rest', 'REST bars counters', 'unknown', valid(http?.completed) && valid(http?.server_errors) ?
    http.completed + ' completed · ' + http.server_errors + ' total server errors; interval needed' : 'REST counters unavailable');
  add('browser', 'Vela / browser receipt', 'unknown', 'Browser delivery and HTF parity unverified');
  add('host', 'CPU / RSS / disk capacity', 'unknown', 'See Storage and Diagnostics; host evidence needed');
  return rows;
}

export function certificationSummary(rows: CertificationRow[]): { state: FlowState; detail: string } {
  const totals: Record<FlowState, number> = { live: 0, fault: 0, degraded: 0, waiting: 0, closed: 0, unknown: 0 };
  for (const row of rows) totals[row.state]++;
  const counts = (state: FlowState) => totals[state];
  const state: FlowState = counts('fault') ? 'fault' : counts('degraded') ? 'degraded' :
    counts('unknown') || !rows.length ? 'unknown' : counts('waiting') ? 'waiting' : counts('closed') ? 'closed' : 'live';
  return { state, detail: counts('live') + ' observed · ' + counts('fault') + ' faults · ' + counts('degraded') +
    ' degraded · ' + counts('unknown') + ' unverified · ' + counts('closed') + ' closed · ' + counts('waiting') + ' waiting' };
}

/** Keep observed problems visible. Missing diagnostics are never converted to
 * a successful certification merely because they are not on the main screen. */
export function primaryCertificationRows(rows: readonly CertificationRow[]): CertificationRow[] {
  const primary = new Set(['identity', 'core', 'price', 'calendar', 'queue']);
  return rows.filter(row => primary.has(row.id) || row.state === 'fault' || row.state === 'degraded');
}
