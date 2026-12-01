# Upstox shared connection pool — foundation

The deployed single shared wire remains the default and is not changed by this
phase. The existing owner union is reused; SYN and SYN+ pricing and candle
history remain untouched.

## Capacity policy

Upstox V3 documents two connections for standard accounts and five for Plus.
Single-mode quotas: LTPC 5000, Greeks 3000, Full 2000. Mixed-mode quotas:
LTPC 2000, Greeks 2000, Full 1500. Treat these as user-wide, never multiply
by socket count. D30 is Plus-only and this planner conservatively caps it at
50 even in mixed mode until the provider interpretation is certified.
Source: https://upstox.com/developer/api-documentation/v3/get-market-data-feed/

PoolPolicy requires an explicit socket budget and local per-socket ceiling.
For the initial rollout use MaxConnections=1; increase only after verifying
entitlement, other Upstox sessions, live measurements and isolation tests.
A local socket ceiling is not a provider quota.

## Phase P1 (this change)

Pure deterministic planner: validate owner union and user-wide budget, retain
existing key-to-slot assignments when possible, allocate new keys to the
lowest available slot, refuse invalid plans atomically. Empty slots are absent
from the plan. No network I/O or change to current runtime behavior.

## Phase P2 — runtime integration (not implemented)

One coordinator owns all socket writers and the desired subscription state.
Open a secondary socket only when the accepted plan needs its slot. Keep
one reader per socket, one decode per received frame, bounded fan-in and a
serialized delivery path. Route subscription changes and health repairs to
the owning slot. Keep production and research workers independent.

Before migrating keys between slots, define and test unsubscribe/subscribe
ordering, stale-frame handling and recovery after partial writes. A failed
secondary must not cause a duplicate subscription or silently mark a missing
instrument healthy. Reconnect with fresh authorization and restore only the
assigned keys; no retry storms. Retire empty sockets without removing shared
owner demand. Keep the existing single-wire path as rollback.

## Phase P3 — certification (not implemented)

Expose actual active sockets, planned vs applied keys, per-socket failure
stage and frame age in the existing admin flow. Exercise mocked reconnect,
partial-write, mode transition, queue overload, slot retirement and shutdown.
Replay both synthetic outputs and compare candles, volume and quality.
Validate with staging market data and quantify throughput/latency before
enabling additional sockets. Never infer live success from a green build.
