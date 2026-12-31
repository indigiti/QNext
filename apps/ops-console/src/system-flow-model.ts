import type { BrowserReceipt } from '../../shared/browser-receipt';
export type FlowState = 'live' | 'fault' | 'waiting' | 'unknown' | 'closed' | 'degraded';
export type FlowNode = { id: string; title: string; state: FlowState; detail: string; route: string };
type Timed = { last_event_time_ms?: number; last_received_time_ms?: number; quality?: string; provider?: string };
type WireSlot = { http_status?: number; slot?: number; active?: boolean; stage?: string; desired_keys?: number; subscriptions?: number; last_frame_ms?: number };
type Wire = { http_status?: number; subscription_mode_counts?: Record<string, number>; pool?: boolean; active?: boolean; active_connections?: number; desired_connections?: number; max_connections?: number; desired_keys?: number; plan_error?: string; repair_drops?: number; slots?: WireSlot[]; stage?: string; last_frame_ms?: number; last_decoded_ms?: number; last_tick_ms?: number; frames?: number; decoded?: number; ticks?: number; subscriptions?: number; sessions?: number };
export type CalendarExpiryEvidence = { calendar_id?: string; certified_until?: string; days_remaining?: number; status?: string };
type Research = { optional_recording_active?: boolean; optional_recording_lane?: { failed?: boolean; closed?: boolean; error?: string; queued?: number; capacity?: number; discarded?: number }; canonical_pipeline_requested?: string; canonical_pipeline_active?: boolean; parallel_boundary_writes?: boolean; current_expiry?: string; next_expiry?: string; full_keys?: number; greek_keys?: number; last_full_option_ms?: number; contract_http_status?: number; retry_at_ms?: number; recovery_at_ms?: number; restarts?: number; total_dropped?: number; stage?: string; failed?: boolean; queued?: number; capacity?: number; dropped?: number; desired_keys?: number; last_processed_ms?: number };
type Synthetic = { canonical_candle_pipeline?: boolean; canonical_activation_blocker?: string; recovery_snapshots?: number; recovery_at?: string; snapshot_at_ms?: number; quality?: string; active_legs?: number; expiry?: string; atm?: number; valid_candidates?: number; rejected_candidates?: number };
type Integrity = { state?: string; close_time_ms?: number; reason?: string };
type Stream = { instrument_id?: string; timeframe?: string; last_published_at_ms?: number; subscribers?: number };
export type StorageRuntime = {
  permanent_history_active?: boolean; dependency_requested?: boolean; dependency_active?: boolean;
  omitted_records?: number; held_records?: number; independent_requested?: boolean; independent_active?: boolean;
};
export type FlowFeed = {
  direct_feeds?: { feeds?: { spec: { instrument_id: string; enabled: boolean }; active?: boolean; provider?: string; exchange?: string; error?: string }[] };
  storage_runtime?: StorageRuntime;
  live_configured?: boolean;
  markets?: { symbol: string; exchange: string; underlying_instrument_id: string; synthetic_instrument_id: string; syn_plus_instrument_id?: string }[];
  live_integrity?: { enabled?: boolean; state?: string; audit_dropped?: number; persist_errors?: number; recent?: { instrument_id?: string; kind?: string; at_ms?: number }[]; series_evidence?: Record<string, { final_events?: number; last_final_open_ms?: number }> };
  telemetry?: {
    providers?: Record<string, Timed>;
    instruments?: Record<string, Timed>;
    synthetics?: Record<string, Synthetic>;
    system_flow?: { upstox?: Wire; shared_research?: Research; market_session?: { date_ist?: string; cash_phase?: string; cash_close?: string; derivative_close?: string; index_expiry_close?: string; calendar_version?: string; policy_version?: string; certified_until?: string; calendar_expiry?: CalendarExpiryEvidence[] } };
    runtime?: {
      process?: { at_ms?: number; rss_bytes?: number; cpu_time_us?: number; goroutines?: number };
      subminute?: { integrity?: { latest?: Record<string, Integrity> } };
      history?: { stage_timings?: Record<string, { active?: number; count?: number; total_us?: number }>; cache?: { budget_exceeded?: boolean; pinned_bars?: number; bars?: number; max_bars?: number }; persistence?: { oldest_pending_age_ms?: number; pending?: number; errors?: number; last_flush_at_ms?: number; queued?: number; capacity?: number; flush_lag_ms?: number; last_error?: string; independent_admission?: boolean; admission_rejected?: number; write_retries?: number; active?: { instrument_id?: string; timeframe?: string; open_time_ms?: number; operation?: string; started_at_ms?: number } } };
      broker?: { ws_write_latency?: { samples?: number; p95_us?: number }; details?: Stream[]; websocket_connections?: number; websocket_opened?: number; websocket_write_errors?: number; dropped_forming?: number };
      http_bars?: { started?: number; completed?: number; in_flight?: number; client_errors?: number; server_errors?: number };
    };
  };
};
export type FlowHealth = { instrument_id: string; symbol: string; status: string; session_state?: string; calendar_id?: string; session_start_ms?: number; session_end_ms?: number; expected: number; present: number; missing: number; degraded: number; last_5s_ms?: number; healthy_pct: number };
export type FlowHealthResponse = { generated_at_ms: number; symbols: FlowHealth[] };

function age(at: number | undefined, now: number): string {
  if (!at || !Number.isFinite(at) || at < 0) return 'No observation';
  if (at > now + 5_000) return 'Invalid future timestamp';
  return Math.max(0, Math.floor((now - at) / 1000)) + 's ago';
}
function freshness(at: number | undefined, now: number, closed: boolean, limit = 15_000): FlowState {
  if (closed) return 'closed';
  if (!at || !Number.isFinite(at) || at < 0) return 'waiting';
  return now - at <= limit && at <= now + 5_000 ? 'live' : 'fault';
}

export function buildFlow(feed: FlowFeed | undefined, health: FlowHealth | undefined, symbol: string, now: number, receipt?: BrowserReceipt): FlowNode[] {
  const t = feed?.telemetry;
  const w = t?.system_flow?.upstox;
  const r = t?.system_flow?.shared_research;
  const selected = t?.instruments?.[symbol];
  const syn = t?.synthetics?.[symbol];
  const isPlus = symbol.endsWith('-SYN+');
  const isSyn = isPlus || symbol.endsWith('-SYN');
  const closed = health?.session_state === 'CLOSED' || health?.session_state === 'BREAK' || health?.status === 'CLOSED';
  const preSession = health?.session_state === 'WAITING' || health?.status === 'WAITING';
  const inactive = closed || preSession;
  const n = (id: string, title: string, state: FlowState, detail: string, route: string): FlowNode => ({ id, title, state, detail, route });
  const selectedProvider = selected?.provider;
  const direct = feed?.direct_feeds?.feeds?.find(f => f.spec.instrument_id === symbol);
  // A synthetic output provider is not its upstream transport. Require
  // positive shared-worker evidence before attributing it to Upstox.
  const sharedPlus = isPlus && Boolean(r) && selectedProvider === 'qnext-syn-plus-shadow';
  const isOtherProvider = Boolean(direct || (selectedProvider && selectedProvider !== 'upstox' && !sharedPlus) || !/^(NSE|BSE|QNEXT):/.test(symbol));
  const decodeFault = w?.stage === 'DECODE_FAILED' || w?.stage === 'NORMALIZE_FAILED';
  const captureFault = w?.stage === 'CAPTURE_FAILED';
  const deliveryFault = w?.stage === 'DELIVERY_FAILED';
  const wireFault = ['AUTHORIZATION_FAILED','CONNECTION_FAILED','SUBSCRIPTION_FAILED','READ_FAILED','DISCONNECTED','STOPPED'].includes(w?.stage ?? '');
  const poolDegraded = Boolean(w?.pool && (w.stage === 'DEGRADED' || w.plan_error ||
    (!inactive && w.slots?.some(slot => !slot.active || freshness(slot.last_frame_ms, now, false) !== 'live'))));
  const poolDetail = w?.pool ? ' · ' + (w.active_connections ?? '—') + '/' + (w.desired_connections ?? '—') + ' active' +
    ' · max ' + (w.max_connections ?? '—') + (w.plan_error ? ' · ' + w.plan_error : '') +
    (w.slots?.length ? ' · ' + w.slots.map(slot => '#' + slot.slot + ' ' + (slot.stage ?? 'unknown') + (slot.http_status ? ' HTTP ' + slot.http_status : '') + ' ' + (slot.subscriptions ?? 0) + '/' + (slot.desired_keys ?? 0)).join(' | ') : '') : '';
  const wireState: FlowState = !w ? 'unknown' : wireFault ? 'fault' : poolDegraded || decodeFault || captureFault || deliveryFault ? 'degraded' : w.stage === 'CONNECTED' ? (inactive ? 'closed' : freshness(w.last_frame_ms, now, false)) : 'waiting';
  const directWire = !isOtherProvider && (!isPlus || Boolean(r));
  const sourceState = directWire ? wireState : direct?.spec.enabled && direct.active === false ? 'fault' : 'unknown';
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
  const formation = t?.runtime?.subminute?.integrity?.latest?.[symbol];
  const audit = feed?.live_integrity;
  const audited = audit?.series_evidence?.[symbol+'|5s'];
  const publishedFinal = isPlus && audit?.enabled === true && audit.audit_dropped === 0 &&
    audit.persist_errors === 0 && (audited?.final_events ?? 0) > 0 && audited?.last_final_open_ms
    ? audited.last_final_open_ms + 5000 : undefined;
  const formationState: FlowState = closed ? 'closed' : preSession ? 'waiting' : formation ?
    (['GOOD', 'CARRY_FORWARD', 'RECOVERED'].includes(formation.state ?? '') ? freshness(formation.close_time_ms, now, false) : 'degraded') :
    publishedFinal ? (freshness(publishedFinal,now,false)==='live' ? 'unknown' : 'degraded') : 'unknown';
  const persistence = t?.runtime?.history?.persistence;
  const persistState: FlowState = persistence?.last_error ? 'fault' : ((persistence?.pending ?? 0) > 0 && Math.max(persistence?.flush_lag_ms ?? 0, persistence?.oldest_pending_age_ms ?? 0) >= 30000) ||
    ((persistence?.capacity ?? 0) > 0 && (persistence?.queued ?? 0) >= Math.ceil(persistence!.capacity! * 0.9)) ? 'degraded' : !health || health.status === 'UNAVAILABLE' || health.status === 'NO_CALENDAR' ? 'unknown' :
    health.missing > 0 || health.degraded > 0 ? 'degraded' : closed ? 'closed' : preSession ? 'waiting' :
    health.expected > 0 && health.present === health.expected ? freshness(health.last_5s_ms, now, false, 30_000) : 'unknown';
  const streams = (t?.runtime?.broker?.details ?? []).filter(s => s.instrument_id === symbol && s.timeframe === '5s');
  const stream = streams.sort((a,b) => (b.last_published_at_ms ?? 0) - (a.last_published_at_ms ?? 0))[0];
  const streamState = !stream ? 'unknown' : closed ? 'closed' : freshness(stream.last_published_at_ms, now, false, 30_000);
  return [
    n('wire', 'Provider connection', sourceState, isOtherProvider ? 'Selected authority: ' + (selectedProvider ?? direct?.provider ?? 'not observed') + (direct?.error ? ' · ' + direct.error : '') : !directWire ? 'Separate SYN+ transport not instrumented here' : (w?.stage ?? 'No transport telemetry') + ' · Upstox' + (w?.http_status ? ' · HTTP ' + w.http_status : '') + poolDetail, 'market'),
    n('receive', 'Frame ingestion', !w || !directWire ? 'unknown' : captureFault ? 'fault' : poolDegraded && !inactive ? 'degraded' : freshness(w.last_frame_ms, now, inactive), directWire ? (w?.frames ?? '—') + ' frames · ' + age(w?.last_frame_ms, now) : 'No source-specific frame telemetry', 'diagnostics'),
    n('decode', 'Decode & normalize', !w || !directWire ? 'unknown' : decodeFault ? 'fault' : poolDegraded && !inactive ? 'degraded' : freshness(w.last_decoded_ms, now, inactive), directWire ? (decodeFault ? w?.stage + ' · ' : '') + (w?.decoded ?? '—') + ' decoded · ' + age(w?.last_decoded_ms, now) : 'No source-specific decode telemetry', 'diagnostics'),
    n('subscriptions', isPlus ? 'SYN+ option state' : 'Subscription demand', isPlus ? researchState : 'unknown',
      isPlus ? researchDetail :
      isOtherProvider ? 'No source-specific subscription telemetry' : (w?.subscriptions ?? '—') + (w?.pool ? '/' + (w.desired_keys ?? '—') + ' applied / desired keys' : ' initial / reconciled keys') + (legs == null ? '' : ' · ' + legs + ' legs'), 'synthetic'),
    n('price', isSyn ? 'Synthetic calculation' : 'Instrument price', deliveryFault && directWire && !isPlus ? 'fault' : priceState, (quality ?? 'No quality') + ' · ' + age(priceAt, now) + (isPlus && syn?.valid_candidates != null ? ' · ' + syn.valid_candidates + ' valid' : ''), isSyn ? 'synthetic' : 'market'),
    n('formation', '5s candle formation', formationState, formation ? (formation.state ?? 'Unknown') + ' · ' + age(formation.close_time_ms, now) : publishedFinal ? 'SYN+ final observed '+age(publishedFinal,now)+' · formation quality unverified' : 'No per-symbol formation evidence', 'candles'),
    n('storage', '5s coverage', persistState, (health ? health.present + '/' + health.expected + ' accepted finals · ' + health.missing + ' missing · not disk proof' : 'No finalized coverage sample') + (persistence?.independent_admission ? ' · independent journal' : '') + (persistence?.pending ? ' · ' + persistence.pending + ' pending' : '') + (persistence?.last_error ? ' · persistence fault' : ''), 'market'),
    n('publish', 'Chart stream broker', streamState, stream ? age(stream.last_published_at_ms, now) + ' · ' + (stream.subscribers ?? 0) + ' subscribers' : 'No active 5s stream observed', 'market'),
    n('chart', 'Browser callback', receipt ? 'live' : 'unknown', receipt ? 'Local WSS callback · ' + receipt.dispatch_us + 'µs dispatch' + (receipt.next_frame_us === undefined ? '' : ' · ' + receipt.next_frame_us + 'µs next-frame opportunity') + ' · not paint proof' : 'No matching recent local callback; broker publish is not delivery proof', 'diagnostics'),
  ];
}
