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


## Shared canonical second formation

The shared pipeline now forms enabled 10s, 15s, 30s and 45s intervals
and 1m from canonical 5s. A 5s source lane is created even when hidden
in the chart selection. The former cash/SYN-only
QNEXT_CANONICAL_SECOND_ROLLUP_PREVIEW switch is no longer necessary.
The same constructor is used by the standalone SYN+ collector, the
canonical live bridge and its journal/checkpoint replay. Restart replay
restores source lanes (1s, 5s, 1m) before dependent targets.

Older independent 10s/45s bars can disagree with the new complete-child
policy when their original source had gaps. Canonical SYN+ activation
continues to preflight existing finals and refuse incompatible history;
auto mode may retain the legacy bridge. Never rewrite old finals merely
to activate this policy. Direct feeds still expose their configured
interval capabilities; this change does not add unsupported subscriptions.

Formation is not write omission. Keep the existing permanent dependency
activation, source durability, exact lineage parity and recovery gates;
unproven records remain physical. No existing files are retired by this
change. Verify with real session evidence before claiming disk reduction.


## Admin dependency cutover

Storage > Advanced retention settings > Canonical write cutover (UTC)
accepts a UTC date, inherit (existing host environment), or off. Save
with the existing confirmation and restart both managed services. A new
date is accepted only with storage actions authorized and the existing
verified permanent-history marker; daily recycle must be disabled.
The request does not create that marker, remove files, authorize an
independent recovery claim or bypass the per-record proof writer.
The two writers read the same saved policy at startup. Check actual
dependency activation and omitted/held counters in Admin. Off disables
the permanent dependency writer after restart; pre-existing live
references remain readable and legacy direct-feed settings are separate.


Managed startup resolves the saved Admin cutover before computing its
storage-profile receipt. The supervisor retains its shared-owner and
permanent-marker prerequisites. Both writers consume that same frozen
environment snapshot rather than rereading a potentially changed policy
mid-startup. A held Admin cutover leaves ordinary physical recording
enabled. Independent backup, per-partition parity and offline
retirement gates remain unchanged.


## Bounded closed-day retirement batches

The stopped maintenance worker scans candidates once per pass and processes
up to eight distinct closed partitions within a 12-second soft scheduling
budget. Each partition still requires exact parity, the existing restore
certificate, stable file identity, independent mounted backup, successful
gzip/checksum roundtrip and a verified stopped runtime. No core candle
retention or deletion permission changes. Admin reports the separate backup
and restore-certificate gates and actual reclaimed bytes from the last pass.
Physical storage savings remain unverified until a deployed worker publishes
a successful receipt and an updated filesystem inventory.
