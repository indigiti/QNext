import { describe, expect, it } from 'vitest';
import { buildFlow, type FlowFeed, type FlowHealth } from './system-flow-model';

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

it('keeps journal errors visible even with a healthy candle sample and isolates direct providers', () => {
  const current: FlowFeed = { telemetry: { ...feed.telemetry,
    instruments: { [symbol]: { provider: 'bitunix' } },
    runtime: { history: { persistence: { independent_admission: true, pending: 3, last_error: 'disk unavailable' } } },
  } };
  expect(state('wire', current)).toBe('unknown');
  expect(state('storage', current)).toBe('fault');
  expect(buildFlow(current, healthy, symbol, now).find(n => n.id === 'storage')?.detail).toContain('independent journal');
});

it('never attributes Upstox transport to an unobserved direct instrument', () => {
  const id = 'OKX:XAU-USDT-SWAP';
  const nodes = buildFlow(feed, undefined, id, now);
  expect(nodes.find(n => n.id === 'wire')?.state).toBe('unknown');
  expect(nodes.find(n => n.id === 'receive')?.state).toBe('unknown');
  expect(nodes.find(n => n.id === 'subscriptions')?.detail).not.toContain('initial / reconciled keys');
});

it('separates closed-session price freshness from historical candle gaps', () => {
  const nodes = buildFlow(feed, {...healthy, session_state: 'CLOSED', missing: 1, present: 4}, symbol, now);
  expect(nodes.find(n => n.id === 'price')?.state).toBe('closed');
  expect(nodes.find(n => n.id === 'storage')?.state).toBe('degraded');
});
it('reports queue saturation even before lag exceeds threshold', () => {
  const current: FlowFeed = { telemetry: { ...feed.telemetry, runtime: { history: { persistence: { queued: 4096, capacity: 4096, pending: 4098, flush_lag_ms: 10 } } } } };
  expect(state('storage', current)).toBe('degraded');
});

it('does not report scheduled breaks as stale or accepted finals as disk proof', () => {
  const nodes = buildFlow(feed, { ...healthy, session_state: 'BREAK' }, symbol, now);
  expect(nodes.find(n => n.id === 'price')?.state).toBe('closed');
  expect(nodes.find(n => n.id === 'formation')?.state).toBe('closed');
  expect(nodes.find(n => n.id === 'storage')?.detail).toContain('not disk proof');
});

it('recognizes the shared SYN+ upstream despite the synthetic output provider name', () => {
  const symbol = 'QNEXT:NIFTY-SYN+';
  const now = 1800000000000;
  const feed: FlowFeed = {telemetry: {instruments: {[symbol]: {provider:'qnext-syn-plus-shadow'}},
    system_flow: {upstox:{stage:'CONNECTED',last_frame_ms:now-1000}, shared_research:{stage:'OPTION_FRAMES_RECEIVED'}}}};
  expect(buildFlow(feed,undefined,symbol,now).find(n=>n.id==='receive')?.state).toBe('live');
  delete feed.telemetry!.system_flow!.shared_research;
  expect(buildFlow(feed,undefined,symbol,now).find(n=>n.id==='receive')?.state).toBe('unknown');
});

it('does not treat a connected socket with stale frames as healthy', () => {
  const stale: FlowFeed = { telemetry: { ...feed.telemetry, system_flow: {
    ...feed.telemetry?.system_flow,
    upstox: { stage: 'CONNECTED', last_frame_ms: now - 60_000 },
  } } };
  expect(state('wire', stale)).toBe('fault');
  expect(state('receive', stale)).toBe('fault');
  const closed = { ...healthy, session_state: 'CLOSED' };
  expect(state('wire', stale, closed)).toBe('closed');
});

it('makes future observations explicit instead of displaying zero seconds ago', () => {
  const future: FlowFeed = { telemetry: { ...feed.telemetry,
    synthetics: { [symbol]: { quality: 'GOOD', snapshot_at_ms: now + 60_000 } },
  } };
  const price = buildFlow(future, healthy, symbol, now).find(n => n.id === 'price');
  expect(price?.state).toBe('fault');
  expect(price?.detail).toContain('Invalid future timestamp');
});
