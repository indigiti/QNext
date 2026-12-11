# U06 raw capture cold archive

Existing hourly raw retention remains a non-destructive preview. Raw capture
is diagnostic and may drop frames under pressure; a candle audit is not
proof that raw or research inputs are unnecessary.

The existing packaged qnext-research-archive command now has a separate
explicit --raw mode. Its interval argument becomes the provider name.
Set private config/raw-backup-root to an existing independent mounted
filesystem, not a path on the source device. For a closed, idle provider day:

    qnext-research-archive PRIVATE_ROOT archive upstox YYYY-MM-DD --raw
    qnext-research-archive PRIVATE_ROOT verify upstox YYYY-MM-DD --raw

The archive is lossless, externally stored, checksummed, fsynced and verified
by decompression. The original remains in place. Archive never overwrites
an existing backup. Before retirement, certify all consumers can operate
without the local raw day, verify restore in staging, stop all writers and
readers, and set config/raw-retirement-enabled to the exact confirmation
RAW RESTORE AND OFFLINE DEPENDENCIES VERIFIED. An independently reviewed
per-day receipt at config/raw-retirement-certificates/PROVIDER/YYYY-MM-DD.json
must contain exactly schema QNEXT.RAW.RETIREMENT/1, provider, utc_day, sha256,
source_bytes, offline_dependencies_verified: true and restore_verified: true.
Use the exact original digest and size reported by verify. The utility never
auto-issues these receipts. Then explicitly run:

    qnext-research-archive PRIVATE_ROOT retire upstox YYYY-MM-DD --raw --offline-confirmed
    qnext-research-archive PRIVATE_ROOT restore upstox YYYY-MM-DD --raw --offline-confirmed

Retirement requires at least 30 UTC days of age, idle source, exact source
checksum, independent backup, stopped runtime, and operator certification.
Restore never overwrites an active source. Existing research archive mode
is unchanged. No marker or backup path is installed. This is reversible
offline retirement, not automated per-file dependency proof or scheduled
deletion. Staging restore and dependency certification remain outstanding.
