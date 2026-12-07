import { describe, expect, it } from 'vitest';
import { buildFlow, describeMissingRanges, type FlowFeed, type FlowHealth } from './system-flow-model';

const now = 1_800_000_000_000;
const symbol = 'QNEXT:NIFTY-SYN+';
const healthy: FlowHealth = {
  instrument_id: symbol, symbol: 'NIFTY-SYN+', status: 'HEALTHY',
  expected: 5, present: 5, missing: 0, degraded: 0, last_5s_ms: now - 5000, healthy_pct: 100,
};
const feed: FlowFeed = {
  telemetry: {
    system_flow: {
      upstox: { stage: 'CONNECTED', last_frame_ms: now - 100, last_decoded_ms: now - 100 },
      shared_research: { stage: 'OPTION_FRAMES_RECEIVED', last_processed_ms: now - 100, desired_keys: 30 },
    },
    synthetics: { [symbol]: { quality: 'GOOD', snapshot_at_ms: now - 1000 } },
  },
};
const state = (id: string, value = feed, health = healthy) => buildFlow(value, health, symbol, now).find(n => n.id === id)?.state;

describe('live system flow evidence', () => {
  it('does not infer chart delivery or formation from healthy storage', () => {
    expect(state('wire')).toBe('live');
    expect(state('price')).toBe('live');
    expect(state('storage')).toBe('live');
    expect(state('formation')).toBe('unknown');
    expect(state('chart')).toBe('unknown');
  });

  it('shows worker failure even when the shared transport remains connected', () => {
    const broken: FlowFeed = { telemetry: { system_flow: { upstox: feed.telemetry?.system_flow?.upstox, shared_research: { failed: true, stage: 'QUEUE_OVERFLOW' } } } };
    expect(state('wire', broken)).toBe('live');
    expect(state('subscriptions', broken)).toBe('fault');
  });

  it('does not report a healthy legacy SYN+ socket from core telemetry', () => {
    const legacy = { telemetry: { system_flow: { upstox: feed.telemetry?.system_flow?.upstox } } };
    expect(state('wire', legacy)).toBe('unknown');
    expect(state('receive', legacy)).toBe('unknown');
  });

  it('keeps historical gaps visible despite fresh prices', () => {
    expect(state('price')).toBe('live');
    expect(state('storage', feed, { ...healthy, present: 4, missing: 1 })).toBe('degraded');
  });

  it('does not hide a failed pool slot behind fresh frames from another', () => {
    const partial: FlowFeed = { telemetry: { ...feed.telemetry, system_flow: {
      ...feed.telemetry?.system_flow,
      upstox: { pool: true, stage: 'DEGRADED', active_connections: 1, desired_connections: 2,
        last_frame_ms: now - 100, last_decoded_ms: now - 100,
        slots: [{ slot: 1, active: true, stage: 'CONNECTED', last_frame_ms: now - 100 },
          { slot: 2, active: false, stage: 'READ_FAILED' }] },
    } } };
    expect(state('wire', partial)).toBe('degraded');
    expect(state('receive', partial)).toBe('degraded');
    expect(state('decode', partial)).toBe('degraded');
    expect(state('price', partial)).toBe('live');
    expect(buildFlow(partial, healthy, symbol, now)[0].detail).toContain('1/2 active');
  });

  it('distinguishes account throttling from healthy spot ingestion', () => {
    const blocked: FlowFeed = { telemetry: { ...feed.telemetry, system_flow: {
      upstox: feed.telemetry?.system_flow?.upstox,
      shared_research: { stage: 'CONTRACT_RATE_LIMITED', contract_http_status: 429, retry_at_ms: now + 60_000 },
    } } };
    expect(state('wire', blocked)).toBe('live');
    expect(state('subscriptions', blocked)).toBe('fault');
    expect(buildFlow(blocked, healthy, symbol, now).find(n => n.id === 'subscriptions')?.detail).toContain('HTTP 429');
  });

  it('does not mark a closed market stale for quiet prices', () => {
    expect(state('price', feed, { ...healthy, status: 'CLOSED' })).toBe('closed');
  });
});

describe('canonical formation and gap evidence', () => {
  it('uses the active SYN+ pipeline rather than the unrelated main ledger', () => {
    const active: FlowFeed = { telemetry: { ...feed.telemetry,
      synthetics: { [symbol]: { canonical_candle_pipeline: true,
        canonical_formation: { state: 'GOOD', close_time_ms: now - 1000 } } },
      runtime: { subminute: { integrity: { latest: { [symbol]: { state: 'MISSING', close_time_ms: now - 1000 } } } } },
    } };
    expect(state('formation', active)).toBe('live');
    expect(state('formation', { telemetry: { ...active.telemetry,
      synthetics: { [symbol]: { canonical_candle_pipeline: true, canonical_formation: null } },
    } })).toBe('unknown');
  });
  it('displays missing ranges in exchange time without inventing timestamps', () => {
    const start = Date.parse('2026-12-07T03:45:00Z');
    expect(describeMissingRanges({ ...healthy, missing: 3, timeline: [
      { start_ms: start, end_ms: start + 15000, state: 'MISSING', buckets: 3 },
    ] })).toBe('09:15:00–09:15:15 (3) IST');
    expect(describeMissingRanges({ ...healthy, missing: 3 })).toContain('timestamps unavailable');
    expect(describeMissingRanges(healthy)).toBe('No missing 5s candles');
  });
});

describe('local browser delivery evidence', () => {
  const receipt = { instrument_id: symbol, timeframe: '5s', received_at_ms: now - 500,
    dispatch: { samples: 16, p95_us: 1024 }, frame_opportunity: { samples: 4, p95_us: 16384 } };
  const chart = (value: typeof receipt) => buildFlow(feed, healthy, symbol, now, value).find(n => n.id === 'chart');
  it('only marks recent matching 5s callback evidence as observed', () => {
    expect(chart(receipt)?.state).toBe('live');
    expect(chart(receipt)?.detail).toContain('tab dispatch p95 1.02 ms');
    expect(chart(receipt)?.detail).toContain('next-frame p95 16.38 ms');
    expect(chart({ ...receipt, instrument_id: 'other' })?.state).toBe('unknown');
    expect(chart({ ...receipt, timeframe: '1m' })?.state).toBe('unknown');
    expect(chart({ ...receipt, received_at_ms: now - 16000 })?.state).toBe('unknown');
    expect(chart({ ...receipt, received_at_ms: now + 1 })?.state).toBe('unknown');
  });
});
