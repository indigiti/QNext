# EA01–EA15 coordinated completion program

Baseline: a2488af43752f91ea04c2b41ae013ef8c553f29b (release #264).

## Stage 1 — integrity, durability and recovery (EA01, EA02, EA03, EA07, EA08, EA09)

First increment: explicit reconstruction failure and bounded source-change retry; safety hold on new Indian omission. Preserve all history and existing read cutovers. Subsequent mandatory gates: durable per-bucket dependency inventory, correction/quality fallback, independent canonical retention across every Go/PHP/Python writer and cleanup worker, checkpoint schema and atomic SYN+ recovery, restart-safe omission with mixed partitions, bounded disk-failure isolation without acknowledging undurable records. Test process crash, partial disk writes, late/corrected source, missing and corrupt checkpoint, mixed-day read, retention and restore. No write cutover or deletion before these gates pass.

## Stage 2 — resource efficiency (EA04, EA05, EA06, EA11, EA12)

First increment: avoid redundant disk fingerprint refresh on locally owned series. Remaining gates: per-instrument persistence coordination, shared revision-consistent source snapshots and multi-timeframe reconstruction, global cache budget with pending durable write protection, incremental native/Pine calculation and Vela delivery, exchange-calendar parity. Preserve indicator math, Vela, live replay and source provenance. Benchmark identical workloads with exact closed-signal parity, including 1500/12000 bars and 1/2/4 panes.

## Stage 3 — operational and release certification (EA10, EA13, EA14, EA15)

Measure comparable host CPU/RSS/I/O, live chart load/paint, memory growth, recovery and provider-capacity headroom. Validate configuration-driven symbol admission, all Admin routes and polling lifecycle, auth/access controls, backups and restoration, full regression and release artifact identity. Require seven-day soak evidence and explicit operator authorization for any storage retirement. Keep current Go/PHP/Vela architecture and SYN/SYN+ formula.

## Completion rules

CI success is not runtime certification. A stage is complete only after all its listed implementation and acceptance gates pass, with a recorded exact source commit and evidence. Missing host access or measurements are INCONCLUSIVE. Proposed improvement targets are not achieved metrics. Do not claim all EA or CS work is complete from this first increment. Do not activate canonical-only writes or delete existing data based on this document.
