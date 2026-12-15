# Coordinated platform completion review — 2026-12-15

Base: main b81cf330a365 (release #296). This document records source-level
dispositions, not production certification. No storage, credential, order,
or live provider settings were changed by this review.

## Implemented candidate

- Adapter directory: independent capability sources and explicit history
  repair capabilities, including unavailable and staging states. Existing
  OKX and Bitunix discovery, versioned direct-feed writes, and NSE/BSE
  minute watchlist remain the authorities. Unsupported exchanges are
  candidates, not live feeds. Dynamic addition of a new provider still
  requires its adapter and entitlement/market-calendar verification.
- Admin: extract the market directory's data loader, share concurrent
  authenticated read-only requests, avoid legacy OKX probes when the
  modern feed-status registry carries the controls. Preserve legacy fallback.
  Other Admin workspaces still require independent modularization review.
- Security: fixed-length, domain-separated prehash for newly written admin
  credentials to avoid bcrypt's 72-byte truncation. Existing unmarked hashes
  remain compatible; rotate them explicitly to gain full-length protection.
  Bound token/session/file/request sizes, reject unsafe/corrupt credential
  files and top-level JSON arrays. No automatic token rotation.
- Vela: use exact 32-bit geometry comparisons and bounded CPU shadows of
  actual WebGL buffers; unchanged geometry needs no upload and small changed
  spans use bufferSubData. Larger changes, new sizes and new buffer identity
  use the full upstream path. Both regular and glow geometry passes share
  the same buffer identity. Maximum retained shadow is 1 MiB per eligible
  buffer. This does not eliminate visible-range tessellation; performance
  and visual parity must be measured. The version-fenced build stays intact.
- Resilience: the static authority plan covers every active underlying and
  fixed option leg; a missing standby mapping retains Upstox-only authority.
  Supplied invalid mappings still fail. Dynamic Dhan option-chain mapping
  is not enabled by this change.
- Deployment: fix the legacy helper's 8080 default and restore a Q0 guard
  across the active loopback configuration defaults.

## Legacy pull request disposition ledger

All 16 pre-existing PR titles, descriptions, changed filenames and relevant
main source paths were reviewed. Do not merge an old branch over newer
market/storage/credential authority code just because it has an old green CI.

| PR | Disposition | Evidence or gap |
| --- | --- | --- |
| #258 | Closed, superseded | PR330 merged grouped Dependabot config; strict exact pinned bundle contract intentionally retained. |
| #234 | Hold for UX parity review | Current admin-shell, modular router and admin-ux-contract tests supersede much of the draft; do not assume its compact view requirements are all satisfied. |
| #205 | Hold for telemetry integration review | live-latency.ts and provider callback instrumentation exist; system-flow-model still does not establish browser receipt as paint evidence. |
| #202 | Hold for release-gate parity review | AGENTS, release verification and staging contracts exist; original built live NIFTY/SYN/SYN+ fixture and branch protection require specific evidence. |
| #177 | Closed, superseded | bitunix.go, provider/bitunix tests and bitunix-staging-gate.md implement the staging adapter; live certification remains separate. |
| #123 | Closed, superseded | syn_plus_volume_reconcile_test.go and applyRevisedHistoricalBar in Lightweight plus provider revision fencing cover the stated live-volume correction. |
| #121 | Retain design RFC | Design-only Smart Zones proposal. No detector, rollout or trading enablement implied. |
| #105 | Hold for exact contract reconciliation | Modern readiness, history_window_guard and versioned release exist; original route inventory and every launcher contract not fully compared. |
| #104 | Retain feature proposal | Certified public advisory delivery must verify exact context/model identity; current tree lacks the proposed dedicated lab_advisory.py. Do not expose uncertified data. |
| #64 | Retain identity proposal | Admin bearer/cookie auth is not authenticated per-user approval governance. Requires actual identity and entitlement enforcement. |
| #63 | Closed, superseded | broker_stats_test, broker_slow_test and load_cert_test plus performance certification. Production proxy soak separate. |
| #62 | Closed, superseded | Modern broker queue/replay tests, 100–1000-client load fixture and performance workflow supersede the older load patch. |
| #61 | Partly reconciled in candidate | Static partial Dhan coverage implemented; dynamic option-chain discovery/registry and live standby certification still absent. |
| #60 | Hold for finality comparison | Calendar-driven candle authority and configurable year extension exist; exact legacy finality parity and host-approved 2027 calendar evidence need review. |
| #59 | Reconciled candidate; close after CI | Existing bootstrap controls, fix remaining ops-helper loopback default and restore Q0 guard. |
| #58 | Retain lifecycle proposal | Current learning.py has hashed datasets and promotion gates. Original strategy lifecycle file is absent and its legacy store has unsafe non-exclusive writes; no live promotion enabled. |

Five legacy PRs were closed with explicit evidence comments against the
already merged main branch. The remaining PRs are not silently treated as
complete. In particular, this phase is not a claim of all-provider live
support, full per-user access governance or a complete GPU geometry cache.
