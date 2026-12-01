# Unified Synthetic Engine migration

Status: U1/U2 foundation candidate — not a runtime cutover.

## Existing behavior (main at 672b767)

Dynamic derivative subscriptions are already Full mode. Production SYN's
normalizer already prefers microprice, midpoint, then LTP. SYN+ uses a separate
research connection, broader strike plan, and one-second snapshots. Do not
silently redefine production SYN as LTP-only or collapse both symbols into
identical prices. Preserve existing history and versions.

## Foundation

- Preserve raw option LTP and selected quote-price provenance on canonical ticks.
- Share the production quote-pricing selector with SYN+; one-sided quantities
  now use midpoint in both paths instead of treating a one-sided book as a
  microprice.
- Introduce an explicit pricing selector in the parity assembler; the default
  remains canonical quote-driven pricing. LTP-only is available as a separate
  strategy and rejects missing LTP rather than inventing a price.
- Dedupe includes option pricing inputs so identical fair prices do not hide
  changed LTP observations.

## Remaining gates

U1: implement ownership-aware shared demand, full/Greek subscription planning
and bounded warm state. Preserve research-only wings/current and next expiry
without adding duplicate provider keys; validate reconnect mode capacity.
U2: implement simultaneous definitions over one option state and generation,
retaining independent candidate windows, timestamps, quality, IDs, versions
and diagnostics. Compare against the legacy shadow with a separate pilot ID.
U3: canonical pipeline and futures-volume alias per index, exactly one writer
per symbol/timeframe; compare 5s/1m/rollups and history after reconnect.
U4: bounded asynchronous research persistence, explicit overflow metrics and
fault tests; no storage or analytics failures in the production tick path.
U5: enable shared transport only after live parity; keep rollback, and retire
the old SYN+ bridge only once exclusive ownership has been verified.
U6: verify each enabled index's strike spacing, expiry, session and volume
authority, and certify non-NSE adapters without assuming Upstox semantics.
U7: CI, race tests, replay, live market comparison, resource/latency baseline,
staging deployment and rollback validation. Do not mark deployment ready
without a green build artifact.

This first change does not change subscription ownership, activate LTP-only
pricing, change the production SYN definition, or retire the research service.
