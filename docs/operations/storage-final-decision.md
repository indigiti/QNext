# Storage final operational decision

Chart-first mode: preserve existing canonical candle formation, historical
5s and 1m, 1s hot retention policy, SYN+ recovery journal and futures volume
ledger. Optional raw capture and full option snapshots are not required for
ordinary live candle formation; disabling them reduces diagnostic replay
and historical option research. Packaged defaults OFF; explicit settings
remain authoritative. Admin Stop optional recording sets both OFF, then
restart deliberately. No new deletion authority.

Existing disk usage will not fall simply because recording is off.
Use a fresh complete inventory to identify exact closed optional option
and raw files. For research, provision the already supported independent
backup filesystem and verify readers/restore, per-day certificates and
retirement. For raw, use existing explicit offline archive/verify/retire
with exact source receipts. Preserve canonical and recovery files.
Do not create fake certificates, remove quarantine as if it were a backup,
or claim reclaimed space until measured. No host storage was changed by
this release. Actual space reclamation requires host access.
