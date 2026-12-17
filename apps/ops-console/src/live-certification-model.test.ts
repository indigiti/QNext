import { describe, expect, it } from 'vitest';
import { buildCertification, certificationSummary, primaryCertificationRows, type CertificationInput } from './live-certification-model';
import { buildFlow, type FlowHealth, type FlowFeed } from './system-flow-model';
import type { OpsStatus } from './api';

const now = 1_800_000_000_000;
const symbol = 'QNEXT:NIFTY-SYN+';
const core = 'a'.repeat(40), release = 'b'.repeat(40);
const health: FlowHealth = { instrument_id: symbol, symbol: 'NIFTY-SYN+', status: 'HEALTHY',
  session_start_ms: now - 60_000, session_end_ms: now + 60_000,
  expected: 12, present: 12, missing: 0, degraded: 0, healthy_pct: 100, last_5s_ms: now - 5000 };
const feed: FlowFeed = { live_configured: true, telemetry: {
  synthetics: { [symbol]: { quality: 'GOOD', snapshot_at_ms: now - 1000 } },
  system_flow: { upstox: { stage: 'CONNECTED', last_frame_ms: now - 1000 }, shared_research: { stage: 'OPTION_FRAMES_RECEIVED' } },
  runtime: { history: { persistence: { pending: 0, queued: 0, capacity: 4096, flush_lag_ms: 0 } } }
}, live_integrity: { enabled: true, audit_dropped: 0, persist_errors: 0,
  series_evidence: { [symbol + '|1m']: { final_events: 3, last_final_open_ms: now - 60_000 } } } };
const status = { marketCore: { health: { ok: true }, ready: { ok: true }, version: { ok: true, body: { commit: core } } } } as OpsStatus;
const input: CertificationInput = { now, symbol, health, healthGeneratedAt: now, feed, status, identityAt: now,
  manifest: { schema: 'QNEXT.RELEASE/1', commit: release, version: release.slice(0,12), component_identity: { market_core: { source_commit: core } } } };
const row = (id: string, overrides: Partial<CertificationInput> = {}) => buildCertification({ ...input, ...overrides }).find(r => r.id === id)!;

describe('Q10 evidence panel', () => {
  it('compares running core source identity rather than overall release commit', () => {
    expect(row('identity').state).toBe('live');
    expect(row('identity', { status: { ...status, marketCore: { ...status.marketCore,
      version: { ok: true, body: { commit: 'c'.repeat(40) } } } } }).state).toBe('fault');
  });
  it('rejects stale or missing identity and wrong manifest', () => {
    expect(row('identity', { identityAt: now - 91_000 }).state).toBe('unknown');
    expect(row('identity', { manifest: { commit: release } }).state).toBe('unknown');
  });
  it('reports healthy finalized coverage separately from price and publication', () => {
    expect(row('storage5s').state).toBe('live');
    expect(row('price').state).toBe('live');
    expect(row('publish1m').state).toBe('live');
    expect(row('publish1m').detail).toContain('not a disk check');
    expect(row('volume').state).toBe('unknown');
    expect(row('browser').state).toBe('unknown');
    expect(certificationSummary(buildCertification(input)).state).toBe('unknown');
  });
  it('uses server session end, even when historical coverage is HEALTHY', () => {
    const closed = { ...health, session_end_ms: now - 1 };
    expect(row('session', { health: closed }).state).toBe('closed');
    expect(row('price', { health: closed }).state).toBe('closed');
    expect(row('storage5s', { health: closed }).state).toBe('closed');
  });
  it('keeps missing candles visible after the market closes', () => {
    expect(row('storage5s', { health: { ...health, session_end_ms: now - 1, present: 11, missing: 1 } }).state).toBe('degraded');
  });
  it('rejects stale, mismatched, malformed and future coverage samples', () => {
    expect(row('storage5s', { healthGeneratedAt: now - 31_000 }).state).toBe('unknown');
    expect(row('storage5s', { healthGeneratedAt: now + 6000 }).state).toBe('unknown');
    expect(row('storage5s', { health: { ...health, instrument_id: 'other' } }).state).toBe('unknown');
    expect(row('storage5s', { health: { ...health, present: 13 } }).state).toBe('unknown');
  });
  it('does not infer open session from missing calendar', () => {
    expect(row('session', { health: { ...health, session_end_ms: undefined } }).state).toBe('unknown');
    expect(row('price', { health: undefined }).state).toBe('unknown');
  });
  it('treats pre-session and first bucket as waiting', () => {
    expect(row('session', { health: { ...health, session_start_ms: now + 1000, status: 'WAITING' } }).state).toBe('waiting');
    expect(row('session', { health: { ...health, status: 'WAITING', expected: 0, present: 0 } }).state).toBe('waiting');
  });
  it('retains volume alerts and refuses incomplete monitor evidence', () => {
    expect(row('volume', { feed: { ...feed, live_integrity: { ...feed.live_integrity,
      recent: [{ instrument_id: symbol, kind: 'SYN_FUTURES_VOLUME_LAG', at_ms: now - 1000 }] } } }).state).toBe('degraded');
    expect(row('publish1m', { feed: { ...feed, live_integrity: { ...feed.live_integrity, audit_dropped: 1 } } }).state).toBe('unknown');
  });
  it('reports queue pressure independent of market session and fails closed for missing counters', () => {
    const pressure: FlowFeed = { telemetry: { runtime: { history: { persistence: { pending: 4096, queued: 4096, capacity: 4096, flush_lag_ms: 100 } } } } };
    expect(row('queue', { feed: pressure }).state).toBe('degraded');
    expect(row('queue', { feed: undefined }).state).toBe('unknown');
  });
  it('reuses the system-flow nodes without changing evidence output', () => {
    const nodes = buildFlow(feed, health, symbol, now);
    expect(buildCertification({ ...input, flowNodes: nodes })).toEqual(buildCertification(input));
  });
  it('does not count cumulative counters as interval certification', () => {
    expect(row('rest', { feed: { telemetry: { runtime: { http_bars: { completed: 100, server_errors: 0 } } } } }).state).toBe('unknown');
    expect(row('wss').state).toBe('unknown');
  });
});

it('distinguishes active storage configuration from actual omitted records and recovery certification', () => {
  const loaded: FlowFeed = { ...feed, storage_runtime: { permanent_history_active: true, dependency_requested: true,
    dependency_active: true, omitted_records: 0, held_records: 3, independent_requested: true, independent_active: true } };
  expect(row('retention', { feed: loaded }).state).toBe('live');
  expect(row('omission', { feed: loaded }).state).toBe('unknown');
  expect(row('recovery', { feed: loaded }).state).toBe('unknown');
  expect(row('omission', { feed: { ...loaded, storage_runtime: { ...loaded.storage_runtime, omitted_records: 2 } } }).state).toBe('live');
  expect(row('recovery', { feed: { ...loaded, storage_runtime: { ...loaded.storage_runtime, independent_active: false } } }).state).toBe('fault');
});

it('flags calendar renewal and expiry independently of selected market session', () => {
  const calendar_expiry = ['NSE_EQ','NSE_FO','BSE_EQ','BSE_FO'].map(calendar_id => ({
    calendar_id, certified_until: '2027-01-01', days_remaining: 17, status: 'WARNING',
  }));
  const evidence = (): FlowFeed => ({ telemetry: { system_flow: { market_session: { calendar_expiry } } } });
  expect(row('calendar', { feed: evidence(), health: {...health, status: 'CLOSED'} }).state).toBe('degraded');
  calendar_expiry[0]!.status = 'EXPIRED';
  calendar_expiry[0]!.days_remaining = 0;
  expect(row('calendar', { feed: evidence() }).state).toBe('fault');
  calendar_expiry.shift();
  expect(row('calendar', { feed: evidence() }).state).toBe('unknown');
});

it('exposes optional recording faults without claiming mandatory data loss', () => {
  const evidence: FlowFeed = { telemetry: { system_flow: { shared_research: {
    optional_recording_active: false,
    optional_recording_lane: { failed: true, discarded: 2, error: 'disk unavailable' },
  } } } };
  expect(row('optional', { feed: evidence }).state).toBe('degraded');
  expect(row('optional', { feed: evidence }).detail).toContain('2 discarded');
  expect(row('optional', { feed: { telemetry: { system_flow: { shared_research: { optional_recording_active: false } } } } }).state).toBe('closed');
});

it('detects oldest stalled write and cache pressure, not just recent flush lag', () => {
  const evidence: FlowFeed = { telemetry: { runtime: { history: {
    cache: { budget_exceeded: true, bars: 100, pinned_bars: 50 },
    persistence: { pending: 1, queued: 0, capacity: 4096, flush_lag_ms: 1, oldest_pending_age_ms: 31_000 },
  } } } };
  expect(row('queue', { feed: evidence }).state).toBe('degraded');
  expect(row('cache', { feed: evidence }).state).toBe('degraded');
  expect(row('cache', { feed: undefined }).state).toBe('unknown');
});

it('uses the direct instrument calendar rather than Indian calendar expiry', () => {
  const id = 'OKX:XAU-USDT-SWAP';
  const rows = buildCertification({ now, symbol: id, healthGeneratedAt: now,
    health: {...health, instrument_id: id, calendar_id: 'OKX_CRYPTO_24_7'},
    feed: {telemetry: {system_flow: {market_session: {calendar_expiry: [
      {calendar_id: 'NSE_EQ', certified_until: '2027-01-01', days_remaining: 0, status: 'EXPIRED'},
      {calendar_id: 'OKX_CRYPTO_24_7', certified_until: '2030-01-01', days_remaining: 1000, status: 'CERTIFIED'},
    ]}}}},
  });
  expect(rows.find(r => r.id === 'calendar')?.state).toBe('live');
});

it('distinguishes accepted final coverage from disk durability during a session break', () => {
  const recess = { ...health, session_state: 'BREAK' };
  expect(row('session', { health: recess }).detail).toBe('Scheduled session break');
  expect(row('price', { health: recess }).state).toBe('closed');
  expect(row('storage5s', { health: recess }).title).toBe('5s accepted final coverage');
  expect(row('storage5s', { health: recess }).detail).toContain('not disk proof');
  expect(row('storage5s', { health: { ...recess, missing: 1, present: 11 } }).state).toBe('degraded');
});

it('shows active persistence duration and separates admission rejections from retries', () => {
  const evidence: FlowFeed = { telemetry: { runtime: { history: {
    persistence: { pending: 1, queued: 0, capacity: 4096, flush_lag_ms: 31_000,
      active: { operation: 'journal_replay', started_at_ms: now - 30_000 },
      admission_rejected: 2, write_retries: 4 },
  } } } };
  const queue = row('queue', { feed: evidence });
  expect(queue.state).toBe('degraded');
  expect(queue.detail).toContain('30000 ms active');
  expect(queue.detail).toContain('2 rejected');
  expect(queue.detail).toContain('4 retries');
});

it('shows store-wide active lock and completed sync timings without claiming a per-request cause', () => {
  const evidence: FlowFeed = { telemetry: { runtime: { history: {
    persistence: { pending: 1, queued: 0, capacity: 4096, flush_lag_ms: 31_000 },
    stage_timings: { stripe_lock: { active: 1, count: 2, total_us: 1000 },
      file_sync: { active: 0, count: 2, total_us: 20000 } },
  } } } };
  const queue = row('queue', { feed: evidence });
  expect(queue.detail).toContain('active stages: stripe_lock');
  expect(queue.detail).toContain('slowest mean: file_sync 10 ms (store-wide)');
});

it('keeps observed faults and degradation visible without turning unverified diagnostics green', () => {
  const rows = buildCertification(input);
  const compact = primaryCertificationRows(rows);
  expect(compact.map(r => r.id)).toContain('identity');
  expect(compact.map(r => r.id)).not.toContain('host');
  const forced = rows.map(r => r.id === 'volume' ? {...r,state:'degraded' as const} : r);
  expect(primaryCertificationRows(forced).map(r => r.id)).toContain('volume');
  expect(certificationSummary(rows).state).toBe('unknown');
});
