# Universal Market Operations Console V2 acceptance baseline

Do not expand the scope or treat CI as live certification. Existing release
#222 contains thirteen admin navigation areas, supported OKX direct-feed
management, Indian/OKX 1s controls, bounded historical reads and verified
offline archival. It is not complete UD1–UD12.

This increment uses Upstox's official paginated instrument search endpoint
(https://upstox.com/developer/api-documentation/instrument-search/).
The authenticated All Symbols page searches NSE/BSE by symbol, name or ISIN,
20 rows at a time, on demand; all provider keys stay authoritative.
One in-flight provider search, one-second minimum interval and a single
30-second cached page bound request and memory costs. No browser token
exposure, raw master download, subscription, history allocation or activation.
Provider search errors are visible. This is search, not automatic full-master
refresh/delist tracking or unified symbol activation.

Remaining acceptance gates (no new feature roadmap):
- UD1: original V2 HTML and authenticated browser comparison; remove dead CSS only after parity.
- UD2–UD5: full master lifecycle, provider capability registry, validated cross-provider desired-state mutation; existing NSE 1m watchlist limited to 12.
- UD6–UD8: production admission, certified routing/failover and additional adapter/calendar coverage.
- UD9: verify separate backup, per-day receipts and automated post-close retention without touching continuous crypto. No unverified deletion.
- UD10–UD12: live integrity, admin security/rollback, end-to-end load and deployment.
- Keep existing Vela, formulas, release budgets and standard NIFTY-only SYN+ behavior.
- Do not imply actual staging deployment, entitlement or live subscriptions from source tests.

The original interactive V2 HTML and staging admin access are not present.
These are concrete acceptance blockers, not reasons to invent new phases.
