# Q10–Q19 delivery register — baseline #194

Source baseline: 1c1a11619af3608a9895f997b9b3e84255cfe17b. This is an implementation register, not live or production certification. Existing Q7/Q8 dependency gates remain binding. No automatic activation of experimental code.

| Phase | Existing basis | Required exit gate / next implementation |
| --- | --- | --- |
| Q10 | Admin system-flow, liveaudit, 5s health, staging probe, Phase 4 collector | Bounded host-local declared-window report (this increment); live all-enabled-feed coverage, persisted vs overlay parity, matched CPU/RSS/REST/WSS, browser receipt, post-deploy automation still pending. |
| Q11 | Q6 auto gap recovery, Upstox recovery status, SYN+ recovery, canonical recovery | Existing recovery capability is not proof of exact ticks. Use the report's advisory recovery evidence; controlled fault drills, retry budgets, independent authority, backoff and safe restart coordination before extending automatic actions. Never invent second bars from 1m. |
| Q12 | Storage inventory, storage maintenance, archive, candle retirement | Report optionally reads filesystem capacity without recursive scan; audit configured policy, observed compression/restore, consumer references, protected canonical history and separate backup before enabling additional retirement. |
| Q13 | Workspace qnext-indicator-engine and Vela, intelligence features | Establish shared confirmed-bar feature contract, stable parameter/revision key, bounded cache and exact Vela parity. No second chart engine. |
| Q14 | Q8 shared calculation/scanner design | After Q13, bounded scanner batches from existing canonical data, measured subscription/memory costs and freshness. |
| Q15 | Vela indicator/HTF execution and existing feature vectors | Confirmed HTF alignment; no lookahead or mutable-final signals; validate historical and live parity. |
| Q16 | Intelligence feature and prediction contracts | Deterministic regime/reversal baseline with explicit uncertainty and leakage-free evaluation; no unsupported BUY/SELL or guaranteed outcomes. |
| Q17 | Isolated Intelligence Lab, Ridge/ML tournament and shadow lifecycle | Add new experiments only within existing lab boundary; calibrated out-of-sample metrics and explicit promotion gates; no external AI on market-data hot path. |
| Q18 | Q7 direct-feed registry and OKX adapter | Validate exact provider symbols, calendar, fees/volume units, reconnect, rate limits and backfill for each additional adapter; no duplication or activation without certification. |
| Q19 | Existing exact-artifact CI, Phase G, Graphify and staging acceptance | Require exact live artifact, documented Q7/Q8/Q10–Q18 evidence, rollback and recovery drills, authorized live workload comparison. No green CI substitution for missing staging evidence. |

## Increment: local scoped acceptance report

Run from an authorized staging host checkout, not a hosted public runner. No runtime packaging, dependency, Admin bundle or market-core hot-path change. The new tool uses only standard-library GETs to loopback, disables redirects and proxy configuration, and limits each request to 4 MiB. It reads the trusted deployed release manifest and compares its component identity with the running core, including a second process identity check after the audit. Declare up to eight instrument IDs and a minute-aligned completed 2–30 minute window contained in a regular session (prefer an unambiguous mid-session interval; no assumption about expiry closes). Requests are serial; at most one calendar and two candle reads per selected symbol. Run sparingly, preferably off peak; no new subscriptions. The response limit does not guarantee storage scan cost.

Example (substitute real manifest, full release commit and selected timestamp bounds):

    python3 scripts/diagnostics/qnext_local_acceptance.py --manifest "$DEPLOYED_MANIFEST" \
      --expected-release "$RELEASE_SHA" --instrument NSE:NIFTY50 \
      --instrument QNEXT:NIFTY-SYN --instrument QNEXT:NIFTY-SYN+ \
      --from-ms "$FROM_MS" --to-ms "$TO_MS" > local-acceptance.json

The JSON report contains aggregate counts, not prices, volumes or secrets. Exit 0 means only the declared chart-API scope passed, 1 means a measured check failed, 2 means evidence unavailable or incomplete. Overall full_live_certification is always false. REST history may overlay futures-proxy volume or use derived history; matching REST values does not prove persisted volume parity or physical duplicate absence. No positive volume claim when source or target is missing or not OBSERVED/FUTURES_PROXY. Calendar is authoritative only for the requested window; symbol catalog is not a complete enabled-feed authority. Gap recovery is cumulative advisory evidence, not a repair authorization. Disk capacity uses statvfs only, no inventory, deletion or policy change. No scheduled task or unattended recovery is installed. Use existing phase4 collector/strict comparison separately for live performance and obtain independent browser and storage evidence before closing Q10.

## Release gates

Run exact-head diagnostic fixtures, existing Q0, Q1-Q5, relevant performance and release verification. Keep deployment and merge separate from live acceptance. PRs should be small and gate-scoped; do not mark Q10–Q19 complete from this report or a roadmap alone.
