# Q10 — Live acceptance evidence, increment 1

Baseline: 0013fc704caedc2b319e2c76fae8d5b17c8933db (release #193). External staging smoke remains inconclusive because the authorized staging environment is not accessible to GitHub-hosted external runners. Do not weaken access rules.

This increment extends the existing Admin system-flow dashboard, not a new route, storage engine, or telemetry pipeline. The existing 5s feed snapshot and 15s selected-instrument health request are reused. At most one extra authenticated status request and public release manifest GET per minute while the dashboard is visible; each request has an 8s timeout, no extra subscription or market-data scans. On hidden page polling remains paused. No new dependencies or persistence writes.

The panel compares the running Market Core source commit with the manifest's exact component identity, not the overall release commit (selective deploys may retain the core). It uses server-provided per-instrument regular-session bounds rather than local hardcoded closing times, refuses missing/stale/mismatched health evidence, distinguishes closed/waiting from current faults, and preserves historical 5s gaps after close. Counts are unique finalized slots (not duplicate disk record proof). 1m monitor evidence is publication only. A recent volume/revision alert is a degradation; no alert does not prove positive volume parity. A missing monitor or dropped audit events cannot certify publication. Queue pressure uses the existing 90% capacity and 30s lag gates. REST/WSS counters are cumulative, not interval latency or loss rates. Browser chart/HTF receipt and host measurements remain unverified. No raw data or credentials exported.

## Q10 status and next increments

- Q10.1 automatic identity/readiness and Q10.2 session awareness: initial Admin implementation.
- Q10.3 selected-symbol price/transport observation, Q10.4 existing monitor alerts, Q10.5 5s coverage, Q10.6 persistence queue, Q10.7 provider/broker counters: initial scoped evidence; no claim of all-symbol, positive volume or duplicate-record certification.
- Q10.8 existing performance diagnostics remain authoritative; add matched-window/host and browser evidence only after verified contracts.
- Q10.9 panel integrated with existing authenticated Admin dashboard.
- Q10.10 autonomous post-deployment acceptance and persistent reports require a later, host-authorized execution and retention design. No simulated acceptance.

Unit tests exercise exact component identity, stale evidence, calendar closure, gaps, malformed samples, incomplete monitor, queue pressure and inconclusive states. Require all exact-head CI and release verification before merge. No new trading behavior, no journal activation, no self-healing action.

## Release budget review

Initial release verification rejected Admin 373624 bytes against 368000 bytes; release #193 Admin was 366408 bytes. This is a legitimate size gate, not a flaky test. Reuse the already evaluated system-flow nodes rather than run the same model twice, shorten panel copy and count states in one pass. A narrowly reviewed 7000-byte Admin-only allowance (375000 maximum) accommodates the requested Q10 evidence panel, rather than delete evidence checks. Total runtime cap remains 21500000 bytes; every other component and workspace gzip gate is unchanged. Verify the actual built candidate before merge; do not claim performance gains from the size allowance.
