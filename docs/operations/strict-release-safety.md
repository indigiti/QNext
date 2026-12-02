# QNeXT release safety standard (mandatory)

## Non-negotiable ownership
- Vela is the primary/default chart engine. No automatic switch to Lightweight; it is manual diagnosis only. Optional chart styles, indicators, plugins, model inference and telemetry must fail independently of the core chart.
- Go Market Core owns canonical ticks, candles, volumes and recovery. PHP is the control plane; Python research must not block ingestion, publishing or persistence. Reuse the existing provider subscription owner; no duplicate connections or unbounded queues.
- Never change SYN/SYN+ pricing, strike selection, volume authority, exchange sessions or history semantics as a side effect of a refactor. Such changes require a separate approved specification, fixture parity and migration plan. Never fabricate missing data or delete history to fix a display issue.

## Change and release gates
| Gate | Required evidence |
|---|---|
| G0 Scope | PR declares affected layers, dependencies, risk, rollback, data/contract impact and tests. No direct pushes to main. |
| G1 Contracts | Q0 and canonical schema/fixture parity; pinned dependencies and reproducible lockfiles. |
| G2 Runtime | Q1-Q5 audit (Go format/vet/race/build, Python tests, frontend typecheck/unit/build and Vela parity); relevant Q6/Q7 checks, no failures, cancelled/skipped required checks or unexplained missing jobs. |
| G3 Browser | Built Vela workspace starts in Chromium with deterministic history and stream fixtures; NIFTY, SYN and SYN+ on 5s and 1m, valid history visible, live stream delivery observed, no uncaught startup errors. Tests must exercise the shipped bundle, not merely import SDK symbols. |
| G4 Fault isolation | Any touched transport or feature requires regression tests for malformed records, stale/rejected data, disconnect/reconnect, subscription changes, market-open/closed boundaries, and optional extension failures as applicable. Valid instruments must continue even when another record fails. No silent validation relaxation. |
| G5 Performance | Run the existing comparative microbenchmark/load suite when changing hot paths, rendering, subscriptions, storage or dependencies; investigate regressions against same-runner baseline and preserve bounded memory, requests and latency. |
| G6 Artifact | Exact reviewed SHA; full DigiOps artifact build, download and identity/inventory verification. PR artifacts are candidates, not deployed releases. Only a successful main release is deploy-ready. |
| G7 Stage acceptance | Deploy to staging only; verify exact deployed SHA, public API, existing history and volume, browser Vela chart delivery, active subscriptions and per-symbol freshness. Verify 5s/1m for NIFTY/SYN/SYN+; other affected symbols and exchanges; refresh, reconnect, symbol/timeframe switching, indicators/templates, HTF and volume. Observe at least 5 continuous minutes during the applicable regular session with no unexplained candle gaps or stale feed. Outside-session testing cannot certify live data. |
| G8 Rollback | Keep previous known-good immutable artifact and config; no destructive migrations. If startup, feed integrity, volume, or service readiness fails, stop rollout and restore the previous artifact through DigiOps; re-run smoke and live checks. |

## GitHub enforcement
Require PRs for main, current-head passing checks (Q0 Contracts, Q1-Q5 Audit / q1-q5-gate, QNext PR Release Verification / release build and downloaded artifact verification, plus applicable checks), approval by another maintainer where available, stale approval dismissal, conversations resolved, branch up-to-date, no force pushes/deletion, no administrator bypass except documented incident procedure. Use the exact check names shown by GitHub Actions. This policy is not itself a GitHub ruleset; a repository administrator must enable and verify enforcement. Do not bypass failures or weaken tests to obtain green.

## Incident rule
P0: blank chart, missing historical data, stale session feed, incorrect OHLC/volume, shared socket collapse. Freeze nonessential feature changes. Capture stage, timestamp, instrument, timeframe, error, release SHA and sanitized telemetry; do not expose credentials. Restore the known-good release if safe, then isolate root cause with a failing regression. A passing build is not a live certification. Report separately: implemented, CI passed, merged, artifact ready, installed, live certified.

## Stage evidence
Run the read-only staging audit against the exact main SHA after DigiOps installation:
```sh
python3 scripts/diagnostics/staging_audit_probe.py --url https://stage.digiti.in/qnext/ --expected-commit FULL_SHA --strict-release
```
Also use the manual QNext Staging Acceptance workflow and attach authenticated live-system-flow evidence and actual browser observations to the release record. This public probe cannot prove live receipt, exchange availability or credentialed telemetry; those are separate gates. Never describe a release as live certified without those observations.
