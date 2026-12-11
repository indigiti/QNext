# U06: lossless 1s cold retention

Default off. A separate staging certification is necessary before enabling.
The existing stopped-window candle retirement process can archive eligible
Indian 1s plain daily files after 7, 30 (default) or 90 UTC calendar days.
5s and 1m are never targets. Compressed or already retired 1s inputs are
excluded. Kept days and existing scan, size and filesystem limits apply.

A complete regular/expiry window and both 1s→5s and 5s→1m OHLCV/provenance
comparisons must pass. This strict audit may leave sparse or corrected
sessions in local storage. The exact normalized 1s digest is saved and
canonical_exact is always false: 5s cannot reconstruct 1s. Existing archive
digest/readback, independent mounted backup, offline check, reference
publication and rollback are mandatory. The existing history reader uses
the verified backup, including later corrections. Never claim raw ticks
are disposable merely because this archive succeeded.

Only after staging restore and reader certification, an operator may set
config/candle-retirement-enabled to the existing confirmation string,
config/candle-1s-retirement-enabled to 1S COLD ARCHIVE AND RESTORE VERIFIED,
config/candle-1s-retention-days to 7/30/90 and configure a separate
candle-backup-root. No marker is shipped or activated. This is local hot
retention, not permanent destruction of historical 1s data. Automatic raw
deletion and research dependency proof remain separate and disabled/held
where not certified.
