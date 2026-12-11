# Indian per-symbol 1s recording

Existing global candle formation remains the master switch. Optional
one_second_disabled lists configured Indian underlying/SYN identities and
QNEXT:NIFTY-SYN+ that should not record 1s. Missing/empty preserves prior
behavior. 5s and 1m remain protected and are not per-symbol switches.
The ordinary pipeline, shared SYN+ formation, standalone collector and
shadow bridge use the same exclusion policy. No history is erased and no
additional subscriptions are created.

Admin Candles & history exposes the selection with the existing save and
restart flow. Existing chart display settings are independent; a disabled
symbol can still show historical 1s data. Historical-only NSE watchlist
symbols are not eligible. Custom environment-overridden SYN+ identities
are outside the standard NIFTY profile. Verify actual runtime formation,
volume overlays and restart recovery before live certification.
