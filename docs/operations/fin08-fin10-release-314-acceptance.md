# FIN08–FIN10 coordinated release acceptance

Baseline: deployed release #314, main 15d8a9cbba78. Candidate PR #351.

- FIN08: bounded finalized Smart Zones cache, Dhan registry capacity checks,
  exact MTF dependency deduplication, single workspace cell snapshot per
  topology event, and retry of the same history page after a rejected request.
- FIN09: preserve worker default, revision-aware MTF recurrence, existing
  streaming opt-in and full model compatibility. No change to Pine formulas,
  alert evaluation, default chart history cap or GPU quality settings.
- FIN10: require exact-head CI, unchanged release size budgets, release
  inventory and downloaded payload verification. After merge require green
  main push workflows and an actual release artifact before distribution.

The 15-interval parity audit is an offline source-tree diagnostic, not a
production binary extension. No forced canonical storage activation, data
deletion, new subscriptions or retired Strategy Lab/Intelligence restoration.

Production acceptance is still separate: representative closed-day canonical
and derived parity; restart/reconnect and feed health; authenticated Admin
acceptance; comparable live CPU, RSS, storage, disk I/O and chart latency.
Legacy PR reconciliation and full adaptive Smart Zones scope are not certified
by these targeted changes. No measured live savings are claimed.
