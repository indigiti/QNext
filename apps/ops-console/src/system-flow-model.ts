export type FlowState = 'live' | 'fault' | 'waiting' | 'unknown' | 'closed' | 'degraded';
export type FlowNode = { id: string; title: string; state: FlowState; detail: string; route: string };
type Timed = { last_event_time_ms?: number; last_received_time_ms?: number; quality?: string; provider?: string };
type WireSlot = { http_status?: number; slot?: number; active?: boolean; stage?: string; desired_keys?: number; subscriptions?: number; last_frame_ms?: number };
type Wire = { http_status?: number; subscription_mode_counts?: Record<string, number>; pool?: boolean; active?: boolean; active_connections?: number; desired_connections?: number; max_connections?: number; desired_keys?: number; plan_error?: string; repair_drops?: number; slots?: WireSlot[]; stage?: string; last_frame_ms?: number; last_decoded_ms?: number; last_tick_ms?: number; frames?: number; decoded?: number; ticks?: number; subscriptions?: number; sessions?: number };
type Research = { canonical_pipeline_requested?: string; canonical_pipeline_active?: boolean; parallel_boundary_writes?: boolean; current_expiry?: string; next_expiry?: string; full_keys?: number; greek_keys?: number; last_full_option_ms?: number; contract_http_status?: number; retry_at_ms?: number; recovery_at_ms?: number; restarts?: number; total_dropped?: number; stage?: string; failed?: boolean; queued?: number; capacity?: number; dropped?: number; desired_keys?: number; last_processed_ms?: number };
type Synthetic = { canonical_formation?: Integrity | null; canonical_candle_pipeline?: boolean; canonical_activation_blocker?: string; recovery_snapshots?: number; recovery_at?: string; snapshot_at_ms?: number; quality?: string; active_legs?: number; expiry?: string; atm?: number; valid_candidates?: number; rejected_candidates?: number };
type Integrity = { state?: string; close_time_ms?: number; reason?: string };
type Stream = { instrument_id?: string; timeframe?: string; last_published_at_ms?: number; subscribers?: number };
export type FlowFeed = {
  live_configured?: boolean;
  telemetry?: {
    providers?: Record<string, Timed>;
    instruments?: Record<string, Timed>;
    synthetics?: Record<string, Synthetic>;
    system_flow?: { upstox?: Wire; shared_research?: Research; market_session?: { date_ist?: string; cash_phase?: string; cash_close?: string; derivative_close?: string; index_expiry_close?: string; calendar_version?: string; policy_version?: string; certified_until?: string } };
    runtime?: {
      subminute?: { integrity?: { latest?: Record<string, Integrity> } };
      history?: { persistence?: { pending?: number; errors?: number; last_flush_at_ms?: number } };
      broker?: { details?: Stream[]; websocket_connections?: number };
    };
  };
};
export type FlowHealthSegment = { start_ms: number; end_ms: number; state: string; buckets: number; reason?: string };
export type FlowHealth = { timeline?: FlowHealthSegment[]; instrument_id: string; symbol: string; status: string; expected: number; present: number; missing: number; degraded: number; last_5s_ms?: number; healthy_pct: number };
export type FlowHealthResponse = { generated_at_ms: number; symbols: FlowHealth[] };

function age(at: number | undefined, now: number): string {
  if (!at || !Number.isFinite(at)) return 'No observation';
  return Math.max(0, Math.floor((now - at) / 1000)) + 's ago';
}
function freshness(at: number | undefined, now: number, closed: boolean, limit = 15_000): FlowState {
  if (closed) return 'closed';
  if (!at || !Number.isFinite(at)) return 'waiting';
  return now - at <= limit && at <= now + 5_000 ? 'live' : 'fault';
}

export type LocalChartDelivery = {
  instrument_id: string; timeframe: string; received_at_ms: number;
  dispatch?: { samples: number; p95_us: number };
  frame_opportunity?: { samples: number; p95_us: number };
};

export function buildFlow(feed: FlowFeed | undefined, health: FlowHealth | undefined, symbol: string, now: number, delivery?: LocalChartDelivery): FlowNode[] {
  const t = feed?.telemetry;
  const w = t?.system_flow?.upstox;
  const r = t?.system_flow?.shared_research;
  const selected = t?.instruments?.[symbol];
  const syn = t?.synthetics?.[symbol];
  const isPlus = symbol.endsWith('-SYN+');
  const isSyn = isPlus || symbol.endsWith('-SYN');
  const closed = health?.status === 'CLOSED';
  const preSession = health?.status === 'WAITING';
  const inactive = closed || preSession;
  const n = (id: string, title: string, state: FlowState, detail: string, route: string): FlowNode => ({ id, title, state, detail, route });
  const selectedProvider = selected?.provider;
  const isOtherProvider = selectedProvider === 'okx' || selectedProvider === 'dhan';
  const decodeFault = w?.stage === 'DECODE_FAILED' || w?.stage === 'NORMALIZE_FAILED';
  const captureFault = w?.stage === 'CAPTURE_FAILED';
  const deliveryFault = w?.stage === 'DELIVERY_FAILED';
  const wireFault = ['AUTHORIZATION_FAILED','CONNECTION_FAILED','SUBSCRIPTION_FAILED','READ_FAILED','DISCONNECTED','STOPPED'].includes(w?.stage ?? '');
  const poolDegraded = Boolean(w?.pool && (w.stage === 'DEGRADED' || w.plan_error ||
    (!inactive && w.slots?.some(slot => !slot.active || freshness(slot.last_frame_ms, now, false) !== 'live'))));
  const poolDetail = w?.pool ? ' · ' + (w.active_connections ?? '—') + '/' + (w.desired_connections ?? '—') + ' active' +
    ' · max ' + (w.max_connections ?? '—') + (w.plan_error ? ' · ' + w.plan_error : '') +
    (w.slots?.length ? ' · ' + w.slots.map(slot => '#' + slot.slot + ' ' + (slot.stage ?? 'unknown') + (slot.http_status ? ' HTTP ' + slot.http_status : '') + ' ' + (slot.subscriptions ?? 0) + '/' + (slot.desired_keys ?? 0)).join(' | ') : '') : '';
  const wireState: FlowState = !w ? 'unknown' : wireFault ? 'fault' : poolDegraded || decodeFault || captureFault || deliveryFault ? 'degraded' : w.stage === 'CONNECTED' ? 'live' : 'waiting';
  const directWire = !isOtherProvider && (!isPlus || Boolean(r));
  const sourceState = directWire ? wireState : 'unknown';
  const blocked = ['CONTRACT_RATE_LIMITED', 'CONTRACT_ACCESS_BLOCKED', 'CAPACITY_REJECTED', 'OPTION_FEED_STALE', 'QUEUE_OVERFLOW', 'SINK_FAILED'].includes(r?.stage ?? '');
  const researchState: FlowState = !r ? 'unknown' : r.failed || blocked || r.stage?.endsWith('_FAILED') ? 'fault' :
    r.stage === 'OPTION_FRAMES_RECEIVED' ? freshness(r.last_full_option_ms ?? r.last_processed_ms, now, inactive) : 'waiting';
  const retry = r?.recovery_at_ms || r?.retry_at_ms;
  const researchDetail = (r?.stage ?? 'Shared worker not observed') + ' · ' + (r?.desired_keys ?? '—') + ' desired' +
    (r?.current_expiry ? ' · ' + r.current_expiry + ' / ' + (r.next_expiry ?? '—') : '') +
    (r?.full_keys != null ? ' · Full ' + r.full_keys + ' / Greeks ' + (r.greek_keys ?? 0) : '') +
    (r?.contract_http_status && r.contract_http_status !== 200 ? ' · HTTP ' + r.contract_http_status : '') +
    (r?.last_full_option_ms != null ? ' · option frame ' + age(r.last_full_option_ms, now) : '') +
    (retry && retry > now ? ' · retry in ' + Math.ceil((retry - now) / 1000) + 's' : '') +
    (r?.restarts != null ? ' · ' + r.restarts + ' restarts' : '');
  const legs = syn?.active_legs;
  const quality = (isPlus ? syn?.quality : selected?.quality)?.toUpperCase();
  const priceAt = isPlus ? syn?.snapshot_at_ms : selected?.last_event_time_ms;
  const priceState = closed ? 'closed' : preSession ? 'waiting' : !feed || !quality ? (priceAt ? 'unknown' : 'waiting') : quality !== 'GOOD' ? 'degraded' : freshness(priceAt, now, false);
  const formation = isPlus && syn?.canonical_candle_pipeline === true
    ? syn.canonical_formation ?? undefined
    : t?.runtime?.subminute?.integrity?.latest?.[symbol];
  const formationState: FlowState = !formation ? 'unknown' : closed ? 'closed' :
    ['GOOD', 'CARRY_FORWARD', 'RECOVERED'].includes(formation.state ?? '') ? freshness(formation.close_time_ms, now, false) : 'degraded';
  const persistState: FlowState = !health ? 'unknown' : health.status === 'CLOSED' ? 'closed' :
    health.status === 'WAITING' ? 'waiting' : health.missing > 0 || health.degraded > 0 ? 'degraded' :
    health.expected > 0 && health.present === health.expected ? freshness(health.last_5s_ms, now, false, 30_000) : 'unknown';
  const streams = (t?.runtime?.broker?.details ?? []).filter(s => s.instrument_id === symbol && s.timeframe === '5s');
  const stream = streams.sort((a,b) => (b.last_published_at_ms ?? 0) - (a.last_published_at_ms ?? 0))[0];
  const streamState = !stream ? 'unknown' : closed ? 'closed' : freshness(stream.last_published_at_ms, now, false, 30_000);
  const receipt = delivery?.instrument_id === symbol && delivery.timeframe === '5s' &&
    Number.isFinite(delivery.received_at_ms) && delivery.received_at_ms <= now && now - delivery.received_at_ms <= 15000 ? delivery : undefined;
  const chartDetail = receipt ? 'Local 5s callback delivery · ' + age(receipt.received_at_ms, now) +
    (receipt.dispatch && receipt.dispatch.samples > 0 ? ' · tab dispatch p95 ' + (receipt.dispatch.p95_us / 1000).toFixed(2) + ' ms' : '') +
    (receipt.frame_opportunity && receipt.frame_opportunity.samples > 0 ? ' · next-frame p95 ' + (receipt.frame_opportunity.p95_us / 1000).toFixed(2) + ' ms' : '') :
    'No recent local 5s receipt; open the matching chart in this browser';
  return [
    n('wire', 'Provider connection', sourceState, isOtherProvider ? 'Selected authority: ' + selectedProvider : !directWire ? 'Separate SYN+ transport not instrumented here' : (w?.stage ?? 'No transport telemetry') + ' · Upstox' + (w?.http_status ? ' · HTTP ' + w.http_status : '') + poolDetail, 'market'),
    n('receive', 'Frame ingestion', !w || !directWire ? 'unknown' : captureFault ? 'fault' : poolDegraded && !inactive ? 'degraded' : freshness(w.last_frame_ms, now, inactive), directWire ? (w?.frames ?? '—') + ' frames · ' + age(w?.last_frame_ms, now) : 'No source-specific frame telemetry', 'diagnostics'),
    n('decode', 'Decode & normalize', !w || !directWire ? 'unknown' : decodeFault ? 'fault' : poolDegraded && !inactive ? 'degraded' : freshness(w.last_decoded_ms, now, inactive), directWire ? (decodeFault ? w?.stage + ' · ' : '') + (w?.decoded ?? '—') + ' decoded · ' + age(w?.last_decoded_ms, now) : 'No source-specific decode telemetry', 'diagnostics'),
    n('subscriptions', isPlus ? 'Research option state' : 'Subscription demand', isPlus ? researchState : 'unknown',
      isPlus ? researchDetail :
      (w?.subscriptions ?? '—') + (w?.pool ? '/' + (w.desired_keys ?? '—') + ' applied / desired keys' : ' initial / reconciled keys') + (legs == null ? '' : ' · ' + legs + ' legs'), 'synthetic'),
    n('price', isSyn ? 'Synthetic calculation' : 'Instrument price', deliveryFault && directWire && !isPlus ? 'fault' : priceState, (quality ?? 'No quality') + ' · ' + age(priceAt, now) + (isPlus && syn?.valid_candidates != null ? ' · ' + syn.valid_candidates + ' valid' : ''), isSyn ? 'synthetic' : 'market'),
    n('formation', '5s candle formation', formationState, formation ? (formation.state ?? 'Unknown') + ' · ' + age(formation.close_time_ms, now) + (formation.reason ? ' · ' + formation.reason : '') : 'No per-symbol formation evidence', 'candles'),
    n('storage', 'Canonical persistence', persistState, health ? health.present + '/' + health.expected + ' persisted · ' + health.missing + ' missing' : 'No persisted health sample', 'market'),
    n('publish', 'Chart stream broker', streamState, stream ? age(stream.last_published_at_ms, now) + ' · ' + (stream.subscribers ?? 0) + ' subscribers' : 'No active 5s stream observed', 'market'),
    n('chart', 'Browser chart receipt', receipt ? 'live' : 'unknown', chartDetail, 'diagnostics'),
  ];
}

// Report actual missing ranges returned by persisted health, not inferred
// market ticks. Limit display length while keeping the full count visible.
export function describeMissingRanges(health?: FlowHealth): string {
  if (!health) return 'No persisted health sample';
  if (health.missing === 0) return 'No missing 5s candles';
  const ranges = (health.timeline ?? []).filter(s => s.state === 'MISSING');
  if (!ranges.length) return health.missing + ' missing · timestamps unavailable';
  const fmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'Asia/Kolkata', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });
  return ranges.slice(0, 5).map(s => fmt.format(s.start_ms) + '–' + fmt.format(s.end_ms) + ' (' + s.buckets + ')').join(' · ') +
    (ranges.length > 5 ? ' · +' + (ranges.length - 5) + ' more ranges' : '') + ' IST';
}
