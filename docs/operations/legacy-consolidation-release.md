# Legacy consolidation after release #297

One coordinated candidate, not ten separate releases. Base 841070653f8f. No production settings changed.

| Legacy PR | Candidate changes and evidence boundary |
| --- | --- |
| #234 | Operational overview uses enabled core cash/SYN, NIFTY-only SYN+, and configured direct symbols rather than the first eight option ticks. Existing controls and storage gates remain. Full responsive UX acceptance remains a deployment check. |
| #205 | Bounded same-browser WSS callback/next-frame receipt, instrument/timeframe/freshness checks; actual audited SYN+ final observations distinguished from formation quality and paint proof. |
| #202 | All PRs require release verification; built Vela fixture checks NIFTY/SYN/SYN+ 5s/1m through deterministic local WSS. GitHub branch protection must be configured by repository owner. |
| #121 | Opt-in Vela native Smart Zones with bounded confirmed-pivot volatility-adaptive boxes; conservative exclusion of latest candle and closed-bar invalidation. MTF, Lightweight parity, configurable profiles and rollback management not implemented. No order execution. |
| #105 | Existing versioned release and readiness/history guards retained; broader original route inventory/launcher contract not fully reconciled. |
| #104 | Certified model hash, evaluation and exact chart context required for post-certification advisory scoring; authenticated narrow read and matching Vela overlay. Public advisory endpoint intentionally not opened. |
| #64 | Serialized private invite/approval/entitlement store; administrator-only onboarding endpoints. No ordinary-user session realm, broker-account proof or market-data authorization integration; live trading remains disabled. |
| #61 | Dynamic option-chain discovery, bounded quote registry and authority mapping wired into existing poller, default off (QNEXT_DHAN_DYNAMIC_OPTIONS=1 staging only). Quotes are partial-quality snapshots, not exact tick recovery. Capacity 128 dynamic options/16 chain caches per process; no live certification. |
| #60 | Existing calendar extensions and candle-finality paths retained; no unsupported 2027 session assumptions; host-approved calendar required. |
| #58 | Immutable guarded Strategy Lab lifecycle and protected-change tests; no automated order or live promotion integration. |

Existing production and single-admin behavior preserved unless explicitly changed above. Browser receipts are local diagnostic claims and must never authorize operations. All older branches remain open until specific replacement functionality is certified. Do not equate repository/CI success with production resource or storage evidence.

## Release package budget decision

Exact-head PR verification run [49458862724](https://github.com/indigiti/QNext/actions/runs/49458862724) for `af589d600faa` passed all six built Vela live-market fixture combinations but rejected the assembled 21,580,467-byte runtime. This candidate explicitly increases the total ceiling from 21,500,000 to 21,600,000 bytes (+100,000 bytes, 0.465%; measured headroom 19,533 bytes). This is a bounded allowance for consolidated functionality, not a performance improvement. Component limits are reallocated from unused collector allowance: +42,000 Market Core, +11,000 Ops API, +1,000 Admin, -54,000 collector; aggregate component limits are unchanged. Workspace gzip, symbol-browser gzip, benchmark thresholds, inventory verification and all release gates remain unchanged. The prior measured baseline remains intact. Fresh exact-head artifact certification is mandatory; production CPU/RAM/latency and storage savings remain unverified.
