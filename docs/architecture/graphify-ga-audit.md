# QNext GA1–GA10 architecture audit

Baseline: main commit 4b0fa4567e058cf00ea7d084cc4990d1ef378746, QNext Release #188, verified artifact 16434637477. PR #218 introduced Graphify as development-only tooling. This follow-up enforces the matching SHA-256 wheel hashes from two successful CI runs (48606495646 and 48607074284), with a Linux x86_64 / CPython 3.12 wheel lock and the existing no-network extraction policy.

## Scope and exit gates

| Phase | Review scope | Evidence required before a runtime change |
|---|---|---|
| GA1 | Potential unused code | Graph candidates plus language-native references, dynamic entrypoints, tests and runtime usage; no automatic deletion |
| GA2 | Duplicate code | Exact-file and normalized-window candidates; review semantics, ownership and parity tests before extraction |
| GA3 | Cycles | File import SCCs; confirm direction and build/runtime coupling, then isolate with focused regression tests |
| GA4 | SYN/SYN+ data-flow integrity | Follow canonical price/candle and futures-volume provenance; run sparse-feed, late revision, restart, REST/WSS and replay parity |
| GA5 | Vela charts and indicators | Preserve Vela primary, chart OHLC and refresh/HTF behavior; test 5s/1m and 1/2/4 panes, measure browser latency |
| GA6 | Storage/research | Inspect history async writes, research multi-sink, retention and recovery; test crash durability, no invented volume, bounded queues |
| GA7 | API/WS | Trace Upstox shared subscriptions/pool and live fan-out; measure subscriptions, backpressure, reconnection, duplicate REST calls |
| GA8 | Module boundaries | Go owns canonical truth, PHP control plane, Python intelligence, Vela presentation; verify cross-layer contracts, no duplicate authorities |
| GA9 | Regression protection | Compare graph candidates to exact baseline, validate findings against source; existing functional checks stay authoritative |
| GA10 | Performance/release | Repeat exact runner workloads, compare release inventories; verify staging live metrics and release routing |

Existing relevant source anchors include:
- services/market-core/internal/runtime/synthetic_router.go
- services/market-core/internal/research/syn_plus.go and shared_live.go
- services/market-core/internal/candle/engine.go
- services/market-core/internal/volumeledger/reconcile.go
- services/market-core/internal/history/async_writer.go
- services/market-core/internal/provider/upstox/shared_subscriptions.go and pool_runtime.go
- services/market-core/internal/stream/websocket.go
- apps/workspace/src/qnext-provider.ts, vela-runtime.ts and charts/vela-history.ts

These paths are starting points, not identified defects. Read the current source and tests before any change. The existing architecture documents market-volume-integrity-framework.md and optimization-opt0-opt12.md identify live evidence requirements; do not infer completed runtime certification from green CI.

## First audit increment

Use the existing offline extraction and source audit, then run audit_baseline.py against the commit-bound graph and source-audit JSON. The CI log emits a bounded read-only summary for GA1–GA9; no graph or source content is uploaded. The source audit is a structural branch proxy, not formal complexity. The no-incoming candidate list is not a dead-code report. All findings require source verification; GA10 still requires representative live/staging evidence. No runtime changes or new trading features in this PR.
