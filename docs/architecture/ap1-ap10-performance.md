# AP1–AP10 performance acceptance

Baseline: release #195, artifact 16445650317, application commit eb0b54f99c850aade624d243bcc176d16d1679f4. The installed Market Core component commit must be independently read from the staging manifest; an artifact match does not prove installation or live performance.

AP extends existing OPT/GA/Q10 work. No new engines, runtime dependencies, storage formats, chart engine switches, pricing formulas, retention changes or budget increases.

| Phase | Current work / next evidence |
|---|---|
| AP1 | Existing loopback Phase 4 collector and strict GA comparator; collect matched live windows with CPU/RSS, requests, event rate and persistence pressure before changing deployment. |
| AP2 | This increment updates only the changed fixed-basket SYN strike and caches the latest-per-leg maximum; rescans on a regressing maximum. The shared Compute path still evaluates all candidates, preserving age/skew/median. SYN+ incremental candidate validity is not included. |
| AP3 | Removes the fixed assembler's duplicated latest-tick map and per-tick full candidate reconstruction. Measure ns/op, B/op and allocs/op using identical existing BenchmarkOptAssemblerLiveTick; no improvement asserted yet. |
| AP4 | Shorter work under the same assembler mutex; no ordering or synchronization change. Profile contention before any further partitioning. |
| AP5 | Existing bounded batching and parallel research persist; durable admission prototype remains inactive. Independent storage, crash/replay and volume durability evidence required. |
| AP6 | Existing shared encoding, exact ordering and bounded subscriber queues; repeat existing 100/500/1000 client workload before changing protocol. |
| AP7 | Vela primary, existing viewport/footprint optimizations; measure actual browser paint, frame time and long tasks across 1/2/4 panes. |
| AP8 | Preserve native Pine worker and HTF scheduling; profile duplicate indicator evaluation and verify refresh, templates and late revisions before changing cache keys. |
| AP9 | Existing bounded history queries, revision cache and storage compression; compare cold/warm scans and retention parity. Never delete chart-required history. |
| AP10 | Exact candidate CI, existing release budgets, artifact identity, Q10 bounded local acceptance, strict matched staging evidence and browser/live parity. Missing evidence is inconclusive. |

## Candidate acceptance
Run existing full Go tests/race checks, including TestAPIncrementalAssemblerReplayParity, which compares every deterministic input with a rebuilt reference basket and explicitly checks unique/tied maximum regressions. Use the existing same-runner optimization comparison with identical workload source. Do not weaken existing gates. No claim of zero allocation or improved latency without measurements.

Before deploying any further candidate, collect release #195 baseline using docs/architecture/ga6-ga10-final-acceptance.md and docs/architecture/go-performance-phase4-baseline.md. Compare exact component revisions, not overall release IDs. Preserve NIFTY, SYN and SYN+ OHLCV, finality, revision and replay semantics. AP phases are not all complete; this is a bounded first source increment with live gates outstanding.

## Second increment after PR #226
AP7: native Vela captured footprint/profile renderers reuse one exact visible-profile result per renderer. Immutable ordered row-group identity and the area setting are the cache key. Changed polls, revised rows, range membership and area changes invalidate it. Geometry, labels, candle state and actual canvas painting are unchanged; no claim of paint speedup without browser evidence. Retention is one previous visible result per renderer, released on destroy. AP1/AP10: retain the original OPT comparison and add a separate same-runner comparison with the exact #195 source and unchanged workloads. This distinguishes cumulative OPT gains from post-#195 gains; it is not a live comparison or proof of installed binary identity. Existing failure thresholds remain. AP8/9 are not completed by this increment.

## Third increment: AP8 native indicator calculation
The native Adaptive EMA session retains one bounded (12,000 bars) numeric OHLC/time snapshot and previous calculation. It checks the exact unchanged prefix, even if bars mutate in place, and recomputes only the affected suffix with the same EMA, ATR, two-pass standard deviation and trend recurrence. A changed numerical input invalidates the entire result; color-only changes reuse numeric calculations while rebuilding the model. Early ATR seed changes recompute that seed. Larger windows use the uncached existing calculation. Returned arrays are not mutated by later calculations; stop clears the cache. This does not cache Pine results across sessions, alter the existing confirmed MTF scheduler, or claim a performance gain before browser measurement. The prefix check and model construction are still O(n). Existing HTF provider in-flight coalescing remains unchanged. Tests compare exact output against cold computation through append, in-place forming/historical revisions, truncation, prepend, settings changes, and original two-pass standard deviation arithmetic. AP8 remains partial until native/Pine/HTF staging parity and performance evidence are collected.

## Fourth increment: remaining runtime hot paths
- AP2/3/4: SYN+ reuses sorted topology after exact current-expiry membership, strike and normalized-side validation. Unknown or ambiguous topology uses the original rebuild. Price, age, skew, diagnostics, median/MAD, expiry and 1s sampling remain unchanged. It still validates every candidate, so this is not a full incremental validity engine.
- AP3/5: options/SYN+ collectors reuse bounded private JSON encoding buffers; release capacities over 512 KiB. Writes remain synchronous with per-append fsync; existing independent stores and ordering remain. No crash-durable admission activation or durability claim.
- AP6: clear discarded/compacted subscriber queue references without altering protected-event priority, replay or coalescing; existing full WebSocket load certification now triggers on stream changes. Verify exact-head CI rather than assuming success.
- AP9: defer materialization of a bounded ordered current-day append suffix; preserve immutable read snapshots, original full rebuild on correction or out-of-order arrival, equal-revision replacement and existing disk/retired-history path. No retention or compression change; cold archive indexing remains evidence-gated.
- AP1/7/8/10: prior profiling, exact #195 benchmark, Vela and native indicator increments remain in force. Full live acceptance requires installed component identity, matched traffic, browser profiles, source/replay parity, recovery drills and persistence counters. No staged deployment or full certification is asserted.
