# Core candle recording and retention target

Approved target: use the existing shared Go candle pipeline for enabled NSE/BSE
core markets and their existing synthetic instruments. NIFTY alone has SYN+.
No new subscriptions are needed solely to add an interval to an existing live
instrument. Minute-only historical watchlist instruments remain minute-only.
Direct exchange feeds have independent capability/configuration contracts.

## Activation

Admin > Candles & history > Enabled timeframes > Enable 1s / 5s / 1m selects
the three intervals without disabling other selected timeframes. Review and
apply with the existing Save & restart action. The chart display menu is
separate. Existing deployed settings and default configurations are unchanged
by this code release. No per-symbol mutation or automatic activation is implied.

## Desired retention (not yet enforced by this preset)

- 1s: permanent recoverable history. Keep locally by default; optional lossless cold archive only if independently certified.
- 5s: permanent protected history; no automatic expiration.
- 1m: permanent protected history.
- Higher timeframes: on-demand only after complete read/rollup parity certification.
- Raw events and optional research: remove only after durability, candle readback,
  dependency and backup checks. Keep synthetic recovery journals, futures volume
  ledgers, and needed replay/research sources protected.

The existing raw capture retention job is an age-based non-destructive preview, not a candle completeness gate. This change does not modify or invoke that job. Do not set destructive
retention or delete any data based on this preset or a complete fixture alone.

For a regular 375-minute session, all 13 core outputs would have at most
355,875 time buckets across 1s/5s/1m, before revisions and storage metadata.
Actual sparse market data, expiry sessions and enabled markets alter counts.
Subminute gaps cannot be reconstructed exactly from minute candles.

## Outstanding release gates

Run the CF01 audit on real closed-session copies for each enabled core instrument,
verify actual formation and chart configuration, live feed sufficiency, OHLCV
and volume authority, restart durability and history load performance. Implement
per-symbol recording profiles in the universal registry and verified retention
with independent session calendars. Do not retire any existing history until
certified. Vela remains the chart renderer.

## Core-only storage target and day removal guard

The Admin whole-day quarantine operation must refuse any active day containing
1s, 5s or 1m files (including gzip and references). This protects mixed days
from accidental removal. Restore remains available for previously quarantined
days. This guard does not authorize derived deletion: use the existing
parity-certified retirement and independent backup workflow instead.
Do not disable higher candle formation yet: chart timeframe selection is a
subset of formation, and the on-demand reader does not cover all ranges,
calendar bars or providers. Suppressing higher persistence remains a separate
certification gate. Existing research/volume recovery dependencies and unknown
files are not disposable. No data is removed by this code change.
