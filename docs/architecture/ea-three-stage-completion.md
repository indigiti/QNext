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

## Stage 1 second increment

EA03: add explicit host policy marker config/canonical-candles-permanent. Presence overrides old blanket market-candle expiry for Go synchronous/async/recovery writers, the isolated durable admission prototype, and the Python automatic/manual/bulk expiry worker; it also disables 1s cold retirement. The marker is applied only with all writers/maintenance stopped, after installing a compatible release; restart all services and verify the effective policy. Never remove the marker on a running host. Existing rolling retention remains available when absent. In permanent mode, unverified derived and calendar history is also held against blanket expiry; only certified backed-up derived retirement is allowed. No marker is created by deployment. The old Indian omission preview remains held and incompatible with permanent mode until its reader/dependency contract is replaced.

EA07: stream the validated SYN+ source journal into private candidate pipeline state instead of retaining the full snapshot slice. Preserve duplicate validation, cutoff, quality, exact OHLC, volume and preflight-before-write behavior. Restart refuses conflicting explicit synthetic versions. This reduces retained snapshot memory, but is not a durable checkpoint or bounded suffix replay; those remain mandatory.

EA09: async admission and retry use the same Store expiration rule as synchronous recovery, including legacy rolling-expiry markers, so a permanently expired queue item is not retried forever. Independent device-backed durable failure isolation is still unactivated and requires deployment verification. No production data removed.

EA02 authority fix: chart history no longer replaces a durable higher-revision candle with a stale broker snapshot or reopens an already-finalized candle using a forming update. Tests cover lower/equal/higher revision and finality. Durable canonical dependency tracking and correction fallback remain open.

## Stage 1 third increment — correction fallback and independent admission

EA02: finalized durable history wins equal-revision live overlays as well as stale revisions. Retired-day canonical reconstruction shares the bounded decoded-byte source hydration path and still falls back to the independently verified original archive on mismatch. This is safe closed-day recovery, not live canonical omission.

EA09: the separate-device admission journal now serializes canonical replay independently of admission. A stalled primary disk no longer holds the independent admission lock; admission remains possible up to the existing hard durable capacity. Failed replay retains ordered records and ambiguous concurrent admission remains fail-closed. Added blocked-primary, capacity and reopen parity coverage. This component still requires host-specific failure-domain certification and live integration; no new production activation is authorized.

EA07 checkpoint preview: QNEXT_SYN_PLUS_RECOVERY_CHECKPOINT=1 permits a private price-only checkpoint after a successful restart recovery. It binds to clean executable VCS revision, exact journal prefix SHA256 and newline boundary, instrument, configured lanes and original sequence. It restores exact recurrence state and price bars, then decodes/replays only the new suffix. Prefix bytes are still hashed, and the full volume ledger and existing durable-history checks run every time. Checkpoint files are bounded, checksummed and atomically replaced with directory fsync. Failure discards the candidate and falls back to full replay. The checkpoint is refreshed after successful recovery, not periodically during live collection; no journal truncation, omission or expiry authorization follows. A release built without clean VCS metadata uses full replay. Tests cover suffix equivalence and corrupt-checkpoint fallback. Staging restart measurements and live checkpoint scheduling remain open.

## Stage 1 fourth increment — durable canonical replay adapter

EA09: the reusable Store.CommitAdmissionBar applies independent journal records under exclusive stopped-writer authority. It validates local partition paths, rejects archived targets, bounds the decoded scan, checks the existing durable revision instead of the optimistic cache, rejects conflicting equal revisions, skips duplicate and superseded records, and fsyncs the file and parent directories before acknowledgement. Crash-after-commit tests now use this adapter rather than a test-only directory-sync function. This is not yet a live integration; the runtime must establish exclusive ownership and ordered routing before activating the independent device.

## Cross-stage resource and operational controls

EA05: opt-in QNEXT_BOUNDED_CURRENT_DAY_CACHE=1 sets a 65,536 logical resident-bar / 128 series budget with least-recently-used whole-series eviction. In-flight hydration and accepted asynchronous finals remain pinned until completion, allowing temporary overage rather than dropping data. Disk history is authoritative on rehydration. This is not a total RSS limit and requires comparable live measurements. EA03/EA14: PHP inventory, operation status, queue authorization and Admin controls honor the permanent-history marker; separate raw/options cleanup remains available. No new cleanup permission or activation. EA08 and the live admission/checkpoint gates remain open.

EA06: native Adaptive EMA preserves immutable unchanged-prefix plot objects across live updates and rebuilds affected suffixes; settings changes and failed delivery invalidate reuse. Full input comparison, array copies and Vela full-model delivery remain. This reduces allocations but does not establish O(1) rendering or Pine parity/performance certification.

EA11: a single bounded immutable closed-day canonical source snapshot is shared across target intervals, with file identity validation on reuse and after hydration, defensive copies before sparse filtering, expiry and source hit/load counters. This avoids repeated source decoding for adjacent timeframe requests, not all aggregation or current-day processing. The extra cache is bounded to 17,280 logical source bars and is separate from target and current-day cache budgets.

EA07 periodic preview: the shared canonical collector now runs one private journal-based checkpoint refresh per instrument every 15 minutes during its session, only with the existing explicit checkpoint option and clean build provenance. It performs no live pipeline mutation, skips unchanged source prefixes, and preserves the previous valid checkpoint on failure. Relative storage roots resolve to absolute checkpoint paths. Prefix hashing and suffix replay still cost I/O/CPU; host measurements and restart/late append verification remain required. No journal truncation is authorized.

## EA02/EA08 durable dependency format

The closed-day certification and recovery component emits a serializable per-bucket dependency manifest with exact source revision vectors, source and target normalized SHA-256, target timestamps and full calendar fingerprint. It scans the original canonical revisions from physical JSONL/gzip with a bounded decoded budget and rejects ambiguous, missing or changed revisions. Test round-trips the manifest, removes a disposable target, appends a source correction, reopens storage and requires exact original Bar parity. This format is intentionally not wired to live omission, retention, or the general Store reader yet: canonical revision-preserving compaction, atomic manifest publication, durable writer ownership and reader integration are mandatory before activation. No permanent target OHLCV duplicate is needed by the resolver when all original source revisions remain intact.

The existing closed-day retirement path now optionally embeds dependency evidence in the already-atomic archive reference, only when it fits a bounded fraction of local allocation. The Go certification step round-trips the proof against actual revision history before publishing. Read recovery first tries ordinary canonical reconstruction, then exact historical revisions, then the verified independent original archive. The existing backup-before-unlink and stopped-maintenance checks remain mandatory. Restore accepts the bounded extended receipt. This integrates EA02 correction fallback for certified retired days, without activating live write omission or requiring all archived days to use the manifest.

Rollback safety: the original 4096-byte retired-reference limit is unchanged. Only small closed-day manifests (at most 16 target buckets, and within the existing reference and local-savings budget) are embedded automatically; larger manifests are currently an offline API contract. A legacy reader ignores the additional key and can still restore the verified archive. The fixture covers restart after source correction with the backup temporarily unavailable and fallback after source loss.

Durable source authority: explicitly scoped partial-target reconstruction and permanent history now use bounded physical source reads, not optimistic current-day cache records. This prevents a pending correction from being cached under an unchanged disk fingerprint. Test verifies the derived value changes only after canonical durability. Legacy non-cutover preview behavior is unchanged.

## Live source reuse and calendar repair

EA11: scoped current-day derived requests share the same one-lane durable snapshot with a five-second maximum lifetime and mandatory physical identity validation. Legacy optimistic sources are not shared. Queued corrections cannot enter the durable snapshot; committed revisions invalidate it. EA04/EA12: historical repair reuses already ordered minute input rather than cloning and sorting it per target, and validates exact minute open/close, identity and complete daily session coverage. Monthly-source calendar repair verifies each distinct month and exact boundaries. Added regressions for duplicate, missing, malformed and mixed-identity children and daily holidays/weekends. Provider calendar bars remain separately authoritative; this is not authorization to retire calendar history.

EA09 operational recovery: Linux qnext-data-collector exposes --replay-admission PRIVATE_ROOT JOURNAL_ROOT --offline-confirmed. It requires the managed desired state and recorded processes to be stopped, takes the existing storage maintenance lock, validates the independent device through the journal owner contract and replays in FIFO order through idempotent durable commits. Strict replay never silently expires an admitted record; blocked records remain pending and the command reports acknowledged/pending counts. Offline confirmation is required because PID files cannot prove unmanaged writer absence. This is the supported offline recovery entry point, not live automatic admission. The per-record recovery scan and device fsync costs must be measured before live integration.

The offline recovery entry point is packaged in the existing data-collector executable instead of the latency-critical Market Core executable. It dispatches before provider credentials, feeds, or research startup. All strict replay, ownership, stopped-state, and maintenance-lock checks remain unchanged. Neither component nor overall release budget is increased.
