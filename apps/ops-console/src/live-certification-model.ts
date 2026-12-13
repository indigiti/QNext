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
  if (h.status === 'CLOSED') return 'closed';
  if (!valid(h.session_start_ms) || !valid(h.session_end_ms) || h.session_start_ms >= h.session_end_ms) return 'unknown';
  if (now < h.session_start_ms) return 'waiting';
  if (now >= h.session_end_ms) return 'closed';
  if (h.status === 'WAITING') return 'waiting';
  return h.status === 'HEALTHY' || h.status === 'CHECK' ? 'live' : 'unknown';
}

export function buildCertification(input: CertificationInput): CertificationRow[] {
  const { now, symbol, feed } = input;
  const health = input.health?.instrument_id === symbol && fresh(input.healthGeneratedAt, now, 30_000) ? input.health : undefined;
  const session = sessionState(health, now);
  const rows: CertificationRow[] = [];
  const add = (id: string, title: string, state: FlowState, detail: string) => rows.push({ id, title, state, detail });
  const status = fresh(input.identityAt, now, 90_000) ? input.status : undefined;
  const manifest = fresh(input.identityAt, now, 90_000) ? input.manifest : undefined;
  const expected = manifest?.component_identity?.market_core?.source_commit;
  const body = status?.marketCore?.version?.body as { commit?: unknown } | undefined;
  const actual = status?.marketCore?.version?.ok === true ? body?.commit : undefined;
  const releaseValid = manifest?.schema === 'QNEXT.RELEASE/1' && sha(manifest.commit) &&
    manifest.version === manifest.commit.slice(0, 12);
  if (!releaseValid || !sha(expected) || !sha(actual)) {
    add('identity', 'Release / Market Core identity', 'unknown', 'Release/component identity unavailable');
  } else {
    add('identity', 'Release / Market Core identity', expected === actual ? 'live' : 'fault',
      'Release ' + manifest.version + ' · core ' + actual.slice(0, 12) + (expected === actual ? ' matches manifest' : ' differs from manifest ' + expected.slice(0, 12)));
  }
  const ready = status?.marketCore?.ready;
  const healthy = status?.marketCore?.health;
  add('core', 'Market Core readiness', !ready || !healthy ? 'unknown' :
    ready.ok === true && healthy.ok === true ? 'live' : 'fault',
    !ready || !healthy ? 'No recent status probe' : 'Health ' + (healthy.ok ? 'PASS' : 'FAIL') + ' · readiness ' + (ready.ok ? 'PASS' : 'FAIL'));
  add('session', 'Instrument session', session, session === 'unknown' ? 'Session evidence unavailable' :
    session === 'live' ? 'Regular session' : session === 'closed' ? 'Outside regular session' : 'Awaiting completed bucket');

  const nodes = input.flowNodes ?? buildFlow(feed, health, symbol, now);
  const node = (id: string) => nodes.find(n => n.id === id);
  const sessionGated = (state: FlowState): FlowState => session === 'live' ? state : session;
  const price = node('price');
  const wire = node('receive');
  add('price', 'Price observation', !feed ? 'unknown' : feed.live_configured === false ? 'degraded' : sessionGated(price?.state ?? 'unknown'), price?.detail ?? 'No price evidence');
  add('transport', 'Provider frame ingestion', !feed ? 'unknown' : sessionGated(wire?.state ?? 'unknown'), wire?.detail ?? 'No frame evidence');

  // The health endpoint deduplicates revisions and counts unique finalized
  // slots. It cannot prove no duplicate physical records exist on disk.
  if (!health || ![health.expected, health.present, health.missing, health.degraded].every(valid) ||
      health.present > health.expected || health.missing !== health.expected - health.present || health.degraded > health.present) {
    add('storage5s', '5s persisted coverage', 'unknown', 'Valid coverage sample unavailable');
  } else {
    const coverageState = health.missing > 0 || health.degraded > 0 ? 'degraded' :
      session === 'live' && health.expected > 0 ? (fresh(health.last_5s_ms, now, 30_000) ? 'live' : 'fault') : session;
    add('storage5s', '5s persisted coverage', coverageState,
      health.present + '/' + health.expected + ' final slots · ' + health.missing + ' missing · ' + health.degraded + ' degraded');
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
  const completeQueue = valid(persistence?.pending) && valid(persistence?.queued) && valid(persistence?.capacity) &&
    persistence.capacity > 0 && valid(persistence?.flush_lag_ms);
  if (!completeQueue || !persistence) {
    add('queue', 'History persistence queue', 'unknown', 'Queue counters unavailable');
  } else {
    const issue = ((persistence.pending! > 0 || persistence.independent_admission) && Boolean(persistence.last_error)) ||
      persistence.flush_lag_ms! >= 30_000 || persistence.queued! >= Math.ceil(persistence.capacity! * 0.9);
    add('queue', 'History persistence queue', issue ? 'degraded' : 'live',
      persistence.pending + ' pending · ' + persistence.queued + '/' + persistence.capacity + ' queued · ' + persistence.flush_lag_ms + ' ms lag');
  }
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
