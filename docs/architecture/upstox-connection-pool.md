# Upstox shared connection pool

The deployed single shared wire remains the default. The existing owner union,
pricing strategies and history processing are reused. This change introduces
an explicitly enabled shared pool, not separate strategy feeds.

## Capacity policy and rollout

Upstox V3 documents two connections for standard accounts and five for Plus.
Single-mode quotas: LTPC 5000, Greeks 3000, Full 2000. Mixed-mode quotas:
LTPC 2000, Greeks 2000, Full 1500. Treat these conservatively as user-wide,
never multiply by socket count. D30 is Plus-only and this planner
conservatively caps it at 50 even in mixed mode.
Source: https://upstox.com/developer/api-documentation/v3/get-market-data-feed/

Set in secrets/qnext.env (non-secret settings shown):

    QNEXT_SHARED_UPSTOX=1
    QNEXT_UPSTOX_POOL_MAX_CONNECTIONS=1
    QNEXT_UPSTOX_POOL_KEYS_PER_CONNECTION=1000
    QNEXT_UPSTOX_POOL_PLUS=0

The one-connection budget retains the existing fast path; the local capacity
setting only affects the opt-in pool. To enable a standard pool after
certification, set the connection budget to 2 and verify other Upstox
sessions leave that budget available. Plus=1 is an explicit entitlement
assertion, not automatic account detection. Invalid configurations fail
closed. Return the budget to 1 for rollback. Legacy ownership requires a
budget of 1. DigiOps reconcile restarts Core on a pool policy change.

## Runtime

The deterministic planner preserves key-to-slot assignments where possible
and deduplicates overlapping production and research owners. Each socket has
a single reader and writer, fresh authorization and an independent bounded
backoff supervisor. Pending key assignments are reserved until the writer
completes a reconcile or closes its socket. Empty slots retire. Local writes
are bounded and the shared delivery path serializes normalization and both
consumers. Production recovery is scoped to the affected slot; authority
failover continues to own recovery in resilience mode.

A pool plan that exceeds the configured budget is refused rather than
silently truncating the desired key set. The previous accepted plan stays
active and the rejection is visible in telemetry. The in-flight mode union is checked against the same account-wide quota;
if a rotation would temporarily exceed it, a release-only pass precedes
expansion. This is conservative and can briefly interrupt mode-changing keys
at capacity. Provider acknowledgment and live boundary behavior still
require certification before enabling pooling.

The admin dashboard reports observed active/desired sockets, per-slot
subscription counts and failure stages. A partial failure cannot be hidden
by a healthy slot. Applied counts indicate completed local writes, not
provider acknowledgment. Frame age and per-symbol quality remain essential.

## Certification gates

Run format, race, audit, lifecycle and existing pricing/history tests. The
mocked pool lifecycle covers expansion, ownership overlap, stale cross-slot
frame filtering, one decode per frame, failed-secondary recovery,
downgrading shared demand, retirement and shutdown. The planner benchmark
measures allocation and CPU overhead; compare before enabling the pool.

Actual Upstox session entitlement, reconnect behavior, mixed-mode limits,
cross-socket frame ordering, SYN/SYN+ candles, volume, quality and latency
require a live staging comparison. Different frame grouping or timing can
change sampled candles even when pricing formulas are identical. Do not
claim bit-for-bit candle parity from mocked delivery or a green build.
