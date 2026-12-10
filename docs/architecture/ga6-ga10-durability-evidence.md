# GA6–GA10 durability and evidence follow-up

Base: 2f8084eda982cef63cac2f28ac012f0034a92459 (release #190). Runtime changes are narrowly scoped to history append integrity and bounded observability.

## GA6: torn-record protection
Canonical JSONL writers and readers cooperate through POSIX file locks on the open file descriptor. The Linux deployment must restart all affected history writers together; older binaries do not honor these locks, and maintenance must still run under the established stopped-writer lifecycle contract. Unsupported platforms fail closed rather than perform an unsafe rollback. On a detected partial write, rollback is restricted to the verified previous EOF and fsynced. A pre-existing non-newline tail is rejected without modifying it. Restart fault tests preserve evidence and previously written records; no automatic truncation of crash remnants. Full-write fsync failures may still result in duplicate records, as previously, with the existing latest-revision reader contract. No new on-disk schema.

This is NOT a crash-durable admission journal. A process killed before queued records reach disk can still lose memory-only records. Persistent filesystem outages cannot be made lossless without an independent durable destination and an explicit single-authority replay contract. Do not enable a speculative secondary journal or claim full crash recovery.

## GA7 and GA10: evidence
Expose fixed process counters for REST bars request starts/completions, active requests, HTTP 4xx/5xx, cumulative handler duration and max duration. Expose cumulative WebSocket opens and write failures. Counts contain no request URLs, symbols, user identifiers or credentials. The existing loopback-only staging baseline tool consumes these counters, reports interval deltas and mean handler duration, and warns about missing/reset counters. Opens are not a measurement of reconnects; handler duration is not browser paint or network RTT.

## GA8 and GA9
Isolate append integrity and REST instrumentation into small reusable modules with targeted fault/response parity tests; retain existing Graphify, Go race, benchmark, Vela and release gates. No change to the candle formula, volume source, retention, data authority, or visual appearance.

## Acceptance still required
1. Exact-head CI and immutable downloaded release verification.
2. Staging deployment of the exact build; stop all writers during activation. Verify history readiness and compare REST/WSS/recorded OHLCV.
3. Live session operator collection using the existing qnext_phase4_baseline.py against the loopback service with actual PID and exact binary commit. Compare representative workloads, CPU/RSS, storage backlog and error counters; independently verify browser paint/HTF and feed recovery.
4. Separate durable-admission journal design and capacity, crash/replay, duplicate revision and independent storage failure certification if that feature is required. Do not describe this increment as completing it.
