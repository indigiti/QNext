# QNeXT repository instructions

Follow [the mandatory release safety standard](docs/operations/strict-release-safety.md) for every change.

- Preserve Vela as primary/default; optional extensions must not prevent chart startup. Preserve all historical data, saved workspace settings, indicators and templates.
- Do not alter synthetic pricing/volume/session rules unless explicitly approved. Keep canonical market truth in Market Core, shared provider ownership, bounded processing and research isolated from realtime ingestion.
- Fix root causes with regression tests. Run relevant tests and all release gates before merging; never suppress validation, fabricate data, weaken tests, bypass failed checks or claim deployment from a CI pass.
- Report exact PR, SHA, checks, artifact, deploy status, and stage/live verification separately. Do not claim live readiness without evidence.
- Do not modify security or rollout gates merely to make a PR green. Any exception requires explicit maintainer approval, documented rationale, compensating tests and rollback.
