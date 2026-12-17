# FD01–FD12 final reconciliation — 2026-12-17

Baseline main: c279802ccf72 (PR #336). PR #337 is the coordinated candidate.
All twelve recorded workflows for f44dc6f2f8bc passed, including Q6 Web Ops,
OPT Performance Baseline and PR Release Verification. This evidence does not
certify subsequent commits or a live host.

## Legacy PR decisions

| PR | Source-level disposition | Remaining evidence |
| --- | --- | --- |
| #234 | Superseded in large part by PR #336 and admin-ux-contract tests | Authenticated responsive page acceptance |
| #205 | Receipt instrumentation (live-latency.ts) and SYN+ recovery tests present | Live local receipt and formation gaps; not paint proof |
| #202 | AGENTS and built Vela release verification present | Repository ruleset enforcement and authenticated staging |
| #121 | Opt-in Smart Zones detector exists | MTF and management/profile parity not complete; no default activation |
| #105 | Readiness and history-window tests exist | Exact launcher/route parity review remains |
| #104 | Retired scope: Intelligence not shipped | Do not restore retired runtime |
| #64 | Admin-only access governance and entitlement store exist | User identity/session, broker proof and API enforcement not complete |
| #61 | Dynamic Dhan mapper and tests exist; opt-in only | Real provider credentials, mapping rollover and failover certification |
| #60 | Calendar extension, finality tests and policy snapshot consistency | Official host-approved 2027 calendars, live session tests |
| #58 | Retired scope: Strategy Lab not shipped | Do not restore retired runtime |

The release workflow explicitly rejects private Strategy Lab and Intelligence
payloads and tests that a retired worker cannot launch. Old source and tests
remain in the repository, not proof of active deployment. Legacy entitlement
keys remain compatible but may not re-enable retired features.

## Delivery gates

| FD | Evidence / outstanding requirement |
| --- | --- |
| 01 | Source dispositions above; do not merge stale branches wholesale. |
| 02 | Calendar consistency, journal validation, Admin credential isolation and rollup hot-path fixes verified on f44dc6f2f8bc; no claim every production fault is resolved. |
| 03 | Canonical readers/writers and 15s recovery parity tests; production lane inventory, exact revision parity, writer activation and safe retirement remain required. |
| 04 | SYN+ restart regression and WSS load passed; verify real provider reconnect and durable recovery on host. |
| 05 | Existing adapters and calendar policies; verify live configured instruments and official future calendars. Candidate catalog does not establish support. |
| 06 | Admin cleanup and filtering tests; authenticated browser page-by-page acceptance remains. |
| 07 | Pine rollover regression and workspace CI; compare actual indicator/tick-to-render timings. |
| 08 | Redundant lookup and allocations reduced; no destructive cleanup authorized by this PR. |
| 09 | Benchmark gate passed after rollup fix; live CPU, RSS, I/O and latency comparison still required. |
| 10 | Admin session isolation tested; latest entitlement snapshot and retired-scope guards require fresh CI. Multi-user enforcement remains open. |
| 11 | Exact-head CI, release payload verification and staging evidence required before certification. |
| 12 | Merge only with green current-head gates and clear disposition of incomplete scope; deploy only a verified production artifact. |

No production configuration, live data, entitlement records, credentials,
retention policy or activation settings were changed. No new baseline or
budget threshold is introduced. The operator gates are not replaceable
with synthetic tests; preserve existing functionality rather than force
activation of unverified features.
