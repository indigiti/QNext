# Storage automation and recovery contract

The supervisor runs metadata inventory and independent low-priority maintenance periodically. Existing explicitly configured storage policy values are preserved. Packaged defaults disable optional raw frame capture and option research persistence (the underlying live feed and synthetic recovery journal are unchanged); secrets and explicit policy overrides take precedence. The guarded historical reconstruction fallback and weekday 17:15 IST intraday provider reconciliation are enabled by default. Set QNEXT_DERIVED_HISTORY_READS=0 or QNEXT_DAILY_HISTORY_REPAIR=0 to roll back their respective behavior.

## One-time policy configuration

In Admin > Storage policy & automation, enable retention actions only after staging certification and the existing server-side storage action gate. Raw retention inherits its existing setting unless changed; research archive staging defaults to seven days. Log compression occurs only for closed logs; expiry is separately opt-in. Retired Lab experiments and complete dormant Quant training generations may be automatically quarantined after 30 or 90 idle days; certified models, active Shadow-Live experiments and promotion records are protected. Quarantine is reversible and does not reclaim disk space. Permanent purge remains deliberate.

## Research source retirement

Before enabling research_auto_retire, verify all readers can consume archived option research or restore it, and suspend external readers/writers during the offline maintenance window. Provision a dedicated mounted backup filesystem and put its absolute, canonical directory path in the private root config/research-backup-root file (one line, not a symlink). The mount must have a different filesystem device from the QNeXT root; it must remain available and have sufficient free capacity. A separate device is a minimum requirement, not proof of independent disaster recovery. Keep a tested external/offsite backup too.

The independent worker in automatic retirement mode writes each eligible option day directly to the separate backup filesystem, or copies a previously staged local archive. It verifies decoded bytes and SHA-256 manifests, then waits for the existing certified retirement window. It skips already backed-up days rather than repeatedly staging the oldest held day. The supervisor processes at most one verified source retirement under its lifecycle lock with a bounded timeout; it does not stop or restart QNeXT for storage management. A missing/unverified backup prevents retirement. Status is available under storage policy maintenance; the last retirement report identifies the day, interval and potential savings. Restore a directly backed-up day with the existing research archive utility and `--external-options`. SYN+ recovery journals and canonical candles are not part of research retirement.

## Not yet authorized for automatic deletion

The canonical candle read adapter only reconstructs a missing, closed target day when the entire source session is present. It deliberately leaves longer requests, partial stored days, current-day history and calendar intervals untouched. Canonical gzip read compatibility, calendar parity, full-range reconstruction and safe write suppression must be certified before any automatic candle compression migration or redundant-file deletion. No automatic 5s recovery from 1m data is supported. No production model or active intelligence dataset is purged automatically.

## Lean mode (10 GB local private-root target)

The optional option recording setting now accepts `off`, `15s` and
`1s+15s`. OFF skips optional collector state, encoding and writes; it
does not disable the shared live option state, SYN/SYN+ calculations or
the independent synthetic journal. The Admin preset explicitly disables optional option and raw capture and,
only if retention actions are enabled, selects seven-day verified closed-log
retention. Raw age scanning remains non-destructive.
Review and save explicitly, back up older raw captures before shortening
retention, and restart deliberately. Existing explicit configuration remains authoritative. The new raw_capture
policy accepts inherit/off/on. OFF overrides both Market Core and legacy
collector capture; ON enables Market Core capture for diagnostic work.
Market Core feed status reports its loaded raw capture configuration.
Raw capture OFF prevents future diagnostic frame replay and raw-based live
integrity certification; deliberately opt in during a controlled audit. Raw retention 0 means disabled cleanup, NOT zero days
of storage or recording OFF.

Use the complete fresh private-root inventory to assess the 10 GB decimal
target; stale/partial results do not certify it. The inventory shows
optional research lanes separately, but bytes shown are not permission to
delete. Inspect existing readers and strategy/ML dependencies before
archiving. Use the existing separate-device backup, verification,
retirement and restore procedure above for eligible closed option days.
Local compressed archives may still consume substantial space; no
automatic local archive purge is introduced. The target does not include
external backup storage. Never purge the synthetic recovery journal,
futures-volume ledger, authoritative candles, active models or unknown
files to meet a quota.

The earlier measured 177.4 GB private-root footprint included 161.5 GB
research and 14.4 GB raw captures. If the latter represented 30 days at a
constant rate, seven days would average about 3.36 GB; this is an estimate,
not a current measurement. The remaining protected and other local data
must fit the balance, including any newly enabled 1s candles. Permanent
1s/5s/1m-only storage and demand-driven derived candles require separate
consumer, full-range parity and live-write certification. Protected data
grows over time, so 10 GB is a target, not an unconditional hard cap.

## India-first dashboard and after-close maintenance

The default market view contains only the enabled NSE/BSE indices and their
existing SYN/SYN+ capabilities. Other exchanges and historical-only NSE
symbols are explicitly selected. Selecting a view never changes subscriptions.
The storage page uses decimal GB consistently and distinguishes saved option
recording configuration from the mode loaded by the running Market Core.

After 17:00 IST on weekdays (and outside the conservative daytime window on
weekends/early mornings), the existing worker stages and verifies closed
option archives. A stopped runtime can retire a verified, separately backed-up
original as before. For automatic retirement **without stopping live feeds**,
first verify there are no conflicting external readers/writers of closed option
JSONL files, test restore from the separate backup device, set option recording
to OFF and restart; enable research_auto_retire via the existing certified host
action gate. The host administrator may then provision
config/research-post-close-certified with the exact single line:

    OPTION RECORDING OFF; CLOSED OPTION READERS AND WRITERS VERIFIED

This marker is not generated by a deployment or the browser. While holding
the supervisor lifecycle lock, the running-runtime retirement path checks
this marker, the policy, the conservative session window, live loopback
Market Core's option_recording=off, closed file age and stable identity,
and separate backup content and manifest before retiring one original.
It never stops OKX or any other feed. A missing/malformed marker, active
recording, unavailable runtime, unsafe file or unverified backup blocks
retirement. Remove the marker to disable the online path. Existing stopped
retirement remains available. Local compressed archives are intentionally
retained; no canonical candles, SYN+ recovery journal or volume ledger are
retired by this path.

### Day-specific research retirement gate

Both automatic retirement modes require a host-produced, per-source receipt
at config/research-candle-certificates/YYYY-MM-DD-INTERVAL.json (INTERVAL
is 1s or 15s). The receipt is **not** generated merely because a file exists
or the current 5s health panel is green. The certifier must determine the
historical symbol scope for that UTC day, verify the persisted 1s, 5s and 1m
sessions (including actual expiry/calendar boundaries), verify OHLC and volume
against the source/authority, and check recovery and reader dependencies.
Missing 1s history or any unresolved gap blocks certification.

Receipt schema: QNEXT.RESEARCH.CANDLE_CERTIFICATE/1, fields day, interval,
source_sha256 and source_bytes matching the verified archive manifest;
historical_scope_verified, volume_authority_verified and
recovery_dependencies_verified must be true. instruments maps each historically
affected supported SYN/SYN+ instrument ID to exactly 1s, 5s and 1m, each with
value VERIFIED. Only NIFTY has SYN+. This is an external verification
attestation, not a built-in automated OHLC/volume auditor. Do not populate
receipts without evidence. A missing or mismatched receipt retains the source
and reports CANDLE_CERTIFICATION_REQUIRED. The final unlink guard rechecks
the receipt. Automatic receipt generation and permanent 1s recording
certification remain outstanding. No actual candle is removed by this worker.

### Read-only historical cleanup preflight

On a stopped runtime or consistent storage copy, use the existing packaged
maintenance helper and installed Market Core binary, for example:

    python3 "$PAYLOAD/deploy/qnext-storage-maintenance" "$ROOT" audit-research-day --day 2026-10-01 --interval 1s --market-core "$PAYLOAD/private/bin/qnext-market-core" --instrument QNEXT:NIFTY-SYN --instrument QNEXT:NIFTY-SYN+

Supply every historically affected synthetic instrument, not today's enabled
set. Repeat for each source day and interval. The report uses the shared Go
history store and reports each 1s/5s/1m coverage and rollup comparison. Exit 3
means blocked, exit 2 means invalid input or source. It never writes a receipt,
repairs candles, or authorizes retirement. Independently verify exact source
identity, calendars, original OHLC/volume authority, readers, recovery and backup
before issuing the existing host certificate. Missing subminute candles must
not be fabricated. Certified staged archives receive backup priority over held
archives; uncertified days do not require a backup before being skipped by the
retirement loop. Existing local staging and disk reserve limits remain.

## Clean unnecessary research (direct backup)

The existing Admin action now shows the optional-research inventory and the
last measured retirement bytes. The action enables the same authenticated
policy, not a new unrestricted delete endpoint. The PHP host action gate,
separate backup device, closed-day eligibility, per-source candle certificate
and offline/after-close reader guards remain mandatory. No host marker is
created by the release. Automatic mode no longer stages new local gzip files;
previous local archives remain for compatibility and are not counted as reclaimed.
Backup staging advances past already backed-up sources even if they lack a
candle certificate. A missing or corrupt backup or certificate retains originals.

To restore a directly backed-up day, stop all dependent writers/readers and
suspend automation, then use the existing packaged helper:

    python3 "$PAYLOAD/deploy/qnext-research-archive" "$ROOT" restore 1s 2026-10-01 --external-options --offline-confirmed

The original bytes are verified before atomic no-clobber restoration. The
external archive is retained. The CLI cannot retire external option sources;
only the existing certified worker can. This is optional option-snapshot cleanup,
not raw-frame cleanup or arbitrary deletion. No canonical candle is touched.

## Admin chart-first cleanup

Use Stop & verify candles, review the verification result, then Clean unnecessary research. The worker operates under the existing stopped supervisor lock and conservative off-session window. It scans one eligible closed option source per invocation, reads historical provider scope from the source, and reuses the canonical Go audit of all affected synthetic 1s/5s/1m lanes and rollup comparisons. NIFTY also checks SYN+. Unknown schema/scope or failed candle audit retains the entire day. This is a distinct explicitly authorized offline archival path: it does not manufacture manual receipts or attest external volume authority. The operator must verify backup/restore and dependent readers before confirming. Direct external archive is preferred; otherwise explicitly confirmed lossless local compression preserves the exact original bytes (not disaster recovery), removes only the verified original, and reports net savings. A local archive is restorable via the existing helper. No raw, derived candles, synthetic journal, volume ledger or strategy data are deleted by this action. The existing host storage-action permission is mandatory for mutation; verification is read-only. Cancel the job before restarting feeds. Actual byte counts are from the worker, not the inventory estimate. Missing candles may cause all days to remain held; no fabrication or forced purge.
