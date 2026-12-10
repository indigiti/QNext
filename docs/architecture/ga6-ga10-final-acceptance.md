# GA6–GA10 final offline acceptance increment

Base 506df33af4f96a433d9c07a0e1220ef9e3ecf8db, release #191. This change adds an isolated Linux durable-admission prototype and a strict staging evidence comparator. It does not activate any new runtime candle path.

## Durable inbox contract

The new internal/history/admission package provides bounded, single-owner FIFO admission for finalized bars only. It uses existing domain.Bar, SHA-256 payload validation, per-record file sync, atomic rename and directory sync before success. On startup it validates pending records and replays oldest first. Capacity is limited to 4096 records, each at most 64 KiB (256 MiB upper logical record payload bound, plus filesystem overhead); there is no unbounded retention. Errors/corruption and ambiguous publication or acknowledgement stop unsafe advancement. The callback must durably and idempotently apply to the existing canonical history, including directory fsync. Replay is at-least-once, not exactly-once. An interrupted temporary publication is unacknowledged and retained for operator inspection. A single exclusive POSIX lock prevents concurrent journal owners.

Open requires pre-created, distinct, non-overlapping non-symlink directories on different device IDs. This is a necessary check, not proof of independent physical failure domains. The test-only internal constructor bypasses only the device check for CI fixtures. Do not expose it through runtime configuration.

The prototype is not imported by Market Core or Data Collector and has no deployment toggle. No new disk traffic or file layout change occurs in live QNeXT. CI tests abrupt process exit after admission and after a synced canonical commit but before journal acknowledgement, ordered retry, capacity, locking, corruption and interrupted publication. The canonical crash fixture validates latest OHLCV/revision semantics, not exactly-once disk records or concurrent authority. The benchmark measures same-device fixture admission + acknowledgement only, with a no-op canonical callback; it cannot certify live throughput.

## Activation gates (not waived by CI)

1. Provision independently durable storage and verify mount/failure domains, permissions, capacity and fsync behavior.
2. Establish one canonical writer/replay authority per stream, including historical repair, SYN+ fallback and collector ownership. Ensure prior acknowledged records cannot overwrite a later equal revision, and canonical file + parent directory metadata is durable before acknowledgement.
3. Explicitly design journal-full/backpressure handling, initialization, restart replay before ingestion, operator handling of torn canonical files and ambiguous journal records. No automatic data deletion, no fabricated volume, no second pricing pipeline.
4. Compare representative live admission rate and latency against measured disk throughput. Test forced termination and independent device failure using disposable staging data. Do not claim protection for bars that were never acknowledged by a durable journal or for simultaneous loss of both devices.

## Strict live evidence procedure

Use the existing loopback-only collector from a checkout of this revision on staging. Use the full Market Core commit from the deployed release manifest, not the overall application commit if selective packaging retained the binary. Take a baseline on #191 with the updated collector, during representative live traffic, before replacing it. Collect again after the next candidate with matched stream/subscriber and REST request workload. Run from repository root:

    python3 scripts/diagnostics/qnext_phase4_baseline.py --expected-commit "$BASE_CORE_SHA" --pid "$CORE_PID" --samples 13 --interval 10 --output baseline.json
    python3 scripts/diagnostics/qnext_phase4_baseline.py --expected-commit "$CANDIDATE_CORE_SHA" --pid "$CORE_PID" --samples 13 --interval 10 --output candidate.json
    python3 scripts/diagnostics/qnext_compare_performance.py baseline.json candidate.json --ga-strict --baseline-commit "$BASE_CORE_SHA" --candidate-commit "$CANDIDATE_CORE_SHA"

Strict mode requires exact distinct full commit IDs, existing comparable live broker/CPU/RSS evidence, a minimum 60-second window with at least three telemetry samples and 100 successful REST requests per window, comparable successful completion rates, no candidate HTTP server errors, no new WSS write errors or dropped forming updates, and sampled persistence flush lag below 30s. Missing/reset telemetry is inconclusive, not a pass. Handler timing is not end-to-end latency; sampled peaks are not continuous maxima. WebSocket opens are not reconnect counts. Independently verify Vela chart/HTF continuity, provider recovery, 5s/1m NIFTY/SYN/SYN+ OHLCV and browser paint. If no valid baseline exists, do not manufacture one. No credentials or raw data are included in the collector report.

GA6–GA10 source-level work is now bounded by these explicit gates. Further consolidation requires measured benefit; do not refactor functioning authority modules merely to improve graph counts.

## External staging audit limitation — release #192

Read-only audit run 48618225029 received HTTP 403 for the release manifest, workspace, catalog, settings and feed status. No historical candle sample could be obtained. A blocked catalog is not evidence of a missing instrument. The acceptance probe now distinguishes PASS, FAIL and INCONCLUSIVE (exit 0, 1 and 2 respectively), requires Vela configuration, and does not interpret an upstream HTML denial as verified application authorization. Server errors, wrong commit, missing instruments in a successfully retrieved catalog and invalid history remain failures. This change is diagnostic-only; no access policy or runtime behavior changes. Run the existing probe on an already authorized host/network during the active session. Do not disable access controls or present offline fixture passes as live certification.
