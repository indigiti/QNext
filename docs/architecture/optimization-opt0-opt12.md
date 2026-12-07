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
