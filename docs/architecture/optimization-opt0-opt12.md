# QNeXT OPT0–OPT12 controlled upgrade

Baseline source: 28cad42a9ba1ec6e41a10c0ec5d6a64ada41b52e. Do not compare staging measurements to this commit unless the installed component manifest confirms that exact source.

## First increment: OPT0 / OPT1

- OPT0: same-runner five-workload Go regression comparison, exact benchmark-body SHA-256, five samples, raw evidence and comparison JSON. The existing 15% regression budget is retained; lack of a gain is not performance improvement. Live CPU/RSS, disk pressure, provider clocks and browser paint still need staging evidence.
- OPT1: protected admin GET/POST /session-policy, private config/session-policy.json, strictly increasing future dates, notice reference, optimistic version check, locked atomic file replacement. Go validates on startup and uses an immutable policy snapshot; both Market Core and legacy collector read the same policy next to QNEXT_MARKET_CONFIG. Missing configuration keeps the built-in rules. Invalid configuration fails startup. Admin shows the stored version; system-flow telemetry reports the loaded version.
- This increment supports the common NSE/BSE non-expiring derivative close in the 15:30–15:59 IST range only. Existing historical 15:30 / 15:40 / 15:45 regimes through 2026-12-07 remain unchanged; cash, expiry cutoff, CAS, exchange-specific holiday calendars and continuous markets are unchanged. Dates shown in tests are fixtures, not official schedules.
- Activation requires an approved off-session restart of all affected runtimes **before** the effective date. Compare stored and loaded versions. Do not apply a missed rule retroactively or run with different policy versions. The admin does not restart services automatically. Future work: general segment rules and holiday extension, version archive, dry run, rollback of future draft, safe hot reload and historic source-policy lineage. The 2027 calendar support window is still a release blocker.

## Subsequent exit gates

| Phase | Acceptance evidence |
|---|---|
| OPT0 | Exact installed revision, live baseline, representative multi-pane and load samples; Go benchmark evidence separate |
| OPT1 | Shared exchange/segment/contract session authority, validated and audited activation, historical parity, 2027 official holidays, no per-tick configuration I/O |
| OPT2 | One canonical SYN+ price/candle authority; REST/WSS/replay OHLCV and revision equivalence; no formula or sampling change |
| OPT3 | Journal and bounded research queues; fault injection, crash recovery, no lost finalized bars or volume; storage delay isolation |
| OPT4 | Exact instrument membership routing, overlap/rotation tests, bounded caches, no dropped relevant ticks |
| OPT5 | Incremental synthetic computation tested against reference formulas and identical deterministic source replay |
| OPT6 | Contention profiles, instrument-local ordering and clock finalization; race tests and benchmark evidence |
| OPT7 | Immutable shared encoded events, bounded subscriber queues, sequence/replay/finality parity; 100/500/1000 clients |
| OPT8 | Native Vela, Pine worker, 1/2/4 pane render/HTF parity, actual browser paint and frame timing |
| OPT9 | Bounded history reads, cold/warm cache latency, revision correctness and recovery tests |
| OPT10 | Exact base/target selective release reconstruction, verification and rollback; private config/history untouched |
| OPT11 | Loaded policy and end-to-end latency evidence, queue pressure, quality and stale-feed states, honest unknowns |
| OPT12 | Exact candidate CI, artifact verification, live exchange close, expiry, CAS, volume, recovery and browser acceptance |

Do not skip gates, weaken persistence semantics, change synthetic formulas, silently switch Vela, or label CI as live certification.

## Integration increment: safe hot-path changes

The same draft PR includes:
- OPT3/6/9: futures ledger reads capture append-only file byte boundaries under the writer lock, then scan those bounded snapshots outside it. Per-record fsync, provenance and fail-closed writes remain unchanged; group commit and research persistence decoupling are not implemented.
- OPT4/5: fixed SYN basket membership is checked before taking the assembler lock. Sorted strike pairs and private scratch buffers are prepared once per basket, and live evaluation omits unused diagnostics through the same pricing/quality function. SYN+ reuses private pair/strike/value buffers without reusing published candidates. Auto-leg routing, incremental per-strike validity and full pipeline partitioning remain open.
- OPT7: shared lazy JSON encoding for live multi-subscriber events. The replay ring retains bars, not cached encoded payloads. Existing sequence/finality/replay contracts and single-client delivery remain.
- OPT8/11: sampled browser next-frame opportunity is exposed separately as window.__QNEXT_FRAME_OPPORTUNITY__(); it is not proof of actual Vela paint. Admin flow shows loaded policy identity and calendar horizon. No chart engine switch or indicator scheduling changes.
- OPT0/12: compare the same existing five workloads plus a public-API-only SYN assembler workload copied byte-for-byte into the exact baseline. No before/after gain is claimed until evidence exists.

OPT2 remains open: do not remove the separate SYN+ live/history paths until same-input OHLCV, finality, revision and volume-recovery parity is established. OPT10 uses the pre-existing exact-base offline release delta workflow; actual DigiOps incremental activation remains unverified. OPT1 still requires general exchange/segment/expiry/holiday configuration and safe activation.

The integration PR is not a complete OPT0–OPT12 implementation. Run exact-head CI, inspect benchmark evidence, then carry out representative staging acceptance before declaring any phase certified.

## Further development increment

- OPT1: dated index-expiry close is separately configurable from the common derivative close. Both runtimes poll the private policy every 30 seconds, install only strictly future append-only changes atomically, and keep the prior snapshot on rejected reload. The admin reports saved/pending, not active; compare the loaded policy version before effective date. This supersedes the earlier restart-only plan for supported future changes. Holiday calendar extensions, independent NSE/BSE segment rules, CAS and policy rollback remain open. No official future holiday dates are asserted.
- OPT2: opt-in `QNEXT_SYN_PLUS_CANONICAL_PIPELINE=1` when shared Upstox is active. One existing canonical pipeline forms 5s/rollups and sends the same aligned final to the main history writer and live broker, including observed expiry closure and late futures-volume revisions. The research collector no longer creates a duplicate history pipeline in this mode. Legacy remains default until sparse-feed, restart, historical, volume and live parity are established. Research sampling and price formulas are unchanged. Never switch modes intra-session.
- OPT4/6/9: exact warm/active/preparing membership limits auto-leg caches and skips unrelated assembler work. Bounded history hydration lock stripes permit unrelated series to hydrate concurrently.
- OPT8: captured flow indexes are weakly cached per immutable poll payload. Native Vela footprint skips invisible cell projection without changing visible profile inputs or chart OHLC.
- OPT11: loaded policy and expiry close are reported by the admin; SYN+ status identifies whether the canonical pipeline is enabled.

This does not complete the full development scope: durable group commit and isolated research I/O, full instrument routing and pipeline partitioning, broad calendar configuration, selective activation and runtime recovery integration, and further native Vela/indicator optimization still require implementation. The new candidate must pass exact-head CI; staging/live certification remains independent.

## Calendar management and persistence isolation increment

- OPT1: the admin supports independently supplied complete holiday years for NSE_EQ, NSE_FO, BSE_EQ and BSE_FO. The next contiguous year is required; an exchange source reference and sorted unique dates are mandatory. No holiday values are shipped as official data. Registry window queries and the NSE derivative watchdog use the extended horizon. The operator must supply official schedules before activation. Intraday cash/derivative timing is still shared between NSE and BSE; special trading sessions and CAS settlement identification remain open.
- Future-only rollback removes only the last scheduled rule or calendar-year entry, rejects current/historical removals, archives the preceding policy privately and generates a new version. The runtime atomically accepts append or rollback of future suffixes, not edits to existing entries. This replaces the earlier append-only limitation. Archived files are evidence, not active policy.
- OPT3: opt-in `QNEXT_RESEARCH_PARALLEL_WRITES=1` uses independent option and SYN+ stores and overlaps work only on second boundaries. Each consumer sees the same immutable normalized update in order. Both durable results are awaited before the next frame; failures reach the supervisor. No unjournaled futures volume or queued research data is acknowledged as durable. The serial path remains the default. The volume ledger still fsyncs each accepted record; true frame-level group commit remains open.
- OPT4/6: exact tick deduplication now retains a fixed-capacity FIFO ring instead of repeatedly shifting and reallocating a slice. Its fingerprint, eviction and delivery semantics are unchanged.
- Added tests for calendar extension and rollback, serial/parallel research JSONL parity and dedupe FIFO wrap-around. Exact-head CI and staging checks remain necessary.
- Remaining development: per-exchange session/expiry policy across all instrument paths, special sessions/CAS, canonical SYN+ recovery and restart parity, durable futures group commit, full routing and pipeline partitioning, indicator execution tuning, DigiOps selective activation, complete tick-to-paint telemetry. The implementation is not yet a full OPT0–OPT12 release.

## Durable history batching and indexed dispatch increment

- OPT3/9: the main store's asynchronous writer drains at most 32 already-queued finals, batches consecutive same-file entries in original FIFO order, and records success only after the shared fsync. A lone entry follows the original immediate persistence path. Existing bounded producer backpressure, retry behavior and latest-revision history reads remain. The in-memory queue is not a write-ahead log; abrupt process loss before fsync can still require recovery. Futures ledger records retain individual fsync before application. The new tests inject a failure before append, then verify durable revision readback; they do not certify power-loss or partial-write repair.
- OPT4: fixed synthetic baskets and dynamic auto-leg managers publish exact input membership to an immutable instrument-indexed router. Registration order is preserved, including overlap, underlying spot updates, preparing and retired legs, and the wildcard activation trigger of a ready pending basket. Unindexed custom consumers conservatively retain all-tick delivery. The lookup is lock-free on the tick path; rebuilding happens only on basket changes.
- OPT11: expose durable batch and batched-record counters through persistence telemetry and the authenticated performance report.
- OPT10/12: PR release verification now also runs for admin/ops API, strategy, configuration, release tooling and certification changes. This does not certify external DigiOps delta activation.
- The 89-commit checkpoint 921da9567530 passed all ten workflows, including the WebSocket resume performance regression gate. New commits require fresh certification.
- Still open: fully independent exchange timing and CAS settlement identification, canonical SYN+ restart/replay parity, futures frame group commit, full pipeline lock partitioning and native indicator optimization, exact external selective deployment activation and actual live exchange-to-browser certification.

## Shared SYN+ activation and certification

- The 113-commit checkpoint `62014edcfac9` passed all ten workflows, including race tests, current-day restart/volume recovery, serial/parallel durable-record parity, performance regression and release verification.
- For the shared Upstox runtime, canonical startup now defaults to `QNEXT_SYN_PLUS_CANONICAL_PIPELINE=auto`: prepare private replay state from the durable current-day journal; validate existing finalized intraday OHLC and source expiry; write recovered finals; install the candidate only after those checks succeed. A pre-write validation failure retains the existing chart path with a visible blocker. There is no automatic fallback after partial or failed history writes. Explicit `1` requires successful recovery, and `0` selects the legacy path for a controlled off-session restart. Do not switch candle authority mid-session.
- `QNEXT_RESEARCH_PARALLEL_WRITES=1` is now the default for shared research; `0` is the explicit serial rollback. Both independent durable results are still awaited at each second boundary.
- The dashboard exposes the actual candle authority, recovery count, preflight blocker and research persistence mode. The example environment file reflects the new defaults. A private deployment environment explicitly setting either flag to 0 must be changed by the operator; release files do not overwrite private environment files.
- Automated fixtures cover clean startup, history-conflict preservation, strict rejection, rollback flags, expiry close, late volume and restart continuation. Before live signoff, inspect both active-mode indicators, 5s/15s/1m history and live OHLCV, higher timeframe completeness, reconnect and restart behavior, and persistence errors. Actual staging journals and authenticated deployment configuration remain unverified; multi-day recovery is not certified. These defaults supersede the earlier opt-in/disabled defaults.
