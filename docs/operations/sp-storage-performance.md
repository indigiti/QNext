# Consolidated SP01–SP15 storage and performance program

Target: shared Go market engine, bounded RAM-first processing, local 30 UTC
calendar days including today for 1s/5s/1m, additional timeframes computed on
demand, optional raw and research recording off. Never fabricate candles.
Settings, script source, templates, recovery and volume authority remain
protected. No arbitrary fixed storage quota: capacity depends on enabled
symbols, trading sessions, measured encoding and actual filesystem overhead.

## Current increment
- SP01/SP12: extend the existing 15-minute metadata inventory, not a new
  scanner. Known partition dates group allocated file blocks across all
  symbols for core candles, other candle files, raw captures, options, SYN+
  journal and local research archives. Unknown/undated storage file bytes
  are separate. Date summaries are capped at 3660 days; Admin shows up to
  120 matching dates at once. Directory blocks, reference targets, metadata,
  links and other mounts are not date-attributed. Date labels are not
  deletion authorization, actual growth or verified reclaimable bytes.
- SP04: correct fresh runtime environment template to raw/optional options
  OFF. Default local research archive staging OFF avoids duplicate files;
  explicit policies remain authoritative; verified external retirement can
  still run when explicitly selected. Active deployment settings must be
  checked after authorized restart.
- SP07: UTC cutoff is today minus 29 days, matching Admin preview. No
  canonical candle expiry is activated in this increment.

## Retained-window implementation increment

- SP05: use existing canonical reconstruction for up to 30 requested UTC
  partitions, including the latest 30 partitions within longer queries.
  For the existing Indian session family, a missing current-day target
  may be reconstructed from a contiguous finalized source prefix; omit
  the unfinished target bucket. Stored targets remain authoritative.
  The existing bounded shared cache separates current and closed days
  (5-second versus one-minute TTL). Add 45s reconstruction from 5s.
- SP07: existing stopped-runtime candle retirement worker now supports
  bounded intentional expiry of known intraday symbol/day partitions.
  The 30-day inclusive UTC cutoff is shared with the Go history Store
  write guard. Expiry protects kept days, recent modifications, hardlinks,
  symlinks, foreign mounts, unknown lanes, calendar bars, recovery data,
  and external backup files. It reports actual removed allocated blocks
  and filesystem free space before/after. At most 32 symbol/day groups
  per pass; exceeding scan bounds fails closed. A partial unlink failure
  reports the completed file removals; retries continue remaining files.
- SP08: lossless 1s gzip compression uses the existing offline compressor,
  with a separate independent reader/index/rollback gate and roundtrip
  checks. No new storage format or dependency.
- SP12: Admin reports the actual expiry configuration marker and last
  retirement-worker evidence, not a simulated success.

Activation is **not automatic on deploy**. The existing supervisor must
own its lifecycle lock and the runtime/collector must already be stopped.
Only after verifying every writer (including legacy collector and repair
paths), readers, kept-day handling and recovery, provision
`config/candle-expiry-30d-enabled` containing exactly
`30 DAY INTRADAY EXPIRY AND ALL WRITERS VERIFIED`.
The shared Go Store loads this at creation and rejects old intraday writes
with an explicit error; retained pins are read-only. A restart is required
to load or remove this policy. Do not certify while any writer bypasses
the shared Store. The worker does not stop feeds or purge calendar bars,
raw/research files, recovery or external backups. Continuous online crypto
maintenance and repair/backfill range clamping remain outstanding.
Do not enable the 1s gzip marker until the 1s readers/index and rollback
are certified; exact marker `config/candle-1s-compression-enabled` with
`1S GZIP READERS INDEX AND ROLLBACK VERIFIED`, in addition to the existing
compression gate.

## Acceptance outstanding
SP01: live physical inventory and complete active-writer audit.
SP02: live latency and queue isolation certification.
SP03: actual per-instrument 1s/5s/1m durable readback and OHLCV parity.
SP04: verify running policy and eliminate derived writes only after SP05.
SP05: shared live/full-range/calendar reconstruction, including other
providers and correction/volume parity. Existing reader is limited.
SP06: verified raw/research/derived removal and actual reclaimed bytes.
SP07: certify the new offline expiry and shared Store guard; audit all
non-Store writers, clamp repair/backfill requests, certify exchange-aware
online scheduling and restart recovery. Prove expired data is not recreated.
SP08: measure compact encoding and safe historical compression.
SP09: verify async persistence, durability, saturation and recovery.
SP10: concurrent multi-application cache/subscription certification.
SP11: minimal sufficient SYN+ journal and volume-ledger recovery.
SP12: date-scoped preview/cleanup, daily growth and actual results.
SP13: measured baseline and post-change CPU/RAM/disk/latency.
SP14: exchange, SYN/SYN+, Vela, Pine and Indie tests (Indie source only
until a supported compiler/runtime is certified).
SP15: exact-head CI, merge, verified DigiOps artifact, staging acceptance.

No destructive storage operation is performed on the live host by this PR. Do not report
disk savings or successful expiry based on inventory, fixture tests or CI.

## Manual date removal

Admin > Storage > selected symbol: Remove is available for active intraday
history older than 10 UTC days, including the legacy protected 1s/5s/1m
lanes. Keep remains an explicit pin; Unkeep first. Manual removal requires
host storage actions enabled, stopped Market Core and collector, and an
explicit irreversible confirmation. It queues one exact symbol/day under
the existing storage lock; the stopped supervisor processes it with the
existing expiry engine and records actual removed allocated bytes. Requests
expire after 30 minutes; interrupted requests must be inspected and resubmitted.
The worker excludes calendar bars, external backups, raw/research and unknown
lanes. Recent writes, links and foreign mounts block removal. Automatic expiry
remains a separate 30-day policy. Manual removals within that window may be
recreated by existing recovery/backfill until those paths are fully certified.
No live host mutation or activation is implied by deployment.

### Manual deletion availability and optional datasets

The authenticated, explicitly confirmed manual removal endpoint is enabled by
default independently of the legacy archive/quarantine gate. Set
`QNEXT_MANUAL_STORAGE_REMOVE_ENABLED=0` in the PHP host environment to disable
it. This does not enable automatic expiry, raw recording, or legacy quarantine.
The date inventory provides separate Remove buttons for nonempty raw captures
and active optional 1s/15s option snapshots older than 10 UTC days. The request
covers all providers or both option intervals for the selected UTC day, not
other dates or datasets. A Keep pin on any symbol that day blocks the shared
dataset removal. The existing stopped supervisor, storage and research locks,
regular-file identity and mount checks remain mandatory. Explicit deletion
sacrifices historical replay/research for that dataset/day without making an
extra local backup. Canonical candles, recovery journals, volume ledgers and
archives are not touched by raw/options removal. No live host action is implied.

### One-click 30-day recycle

Admin > Storage > Recycle older than 30 days requests permanent deletion of
all known active intraday candle partitions, raw captures and optional option
snapshots strictly before the UTC date of the request minus 29 days (today is
day one). Explicit Keep pins survive; a pin protects shared raw/options data
for that date. Calendar candles, SYN+ journals, volume ledgers, local/external
archives and unknown paths remain excluded. No new backup is created.
The API accepts the request while running, but execution still requires the
existing supervisor stopped-window and offline guards; it never stops or
restarts a feed itself. Requests expire after 24 hours. Each pass handles up
to twelve optional dataset/dates and 32 candle symbol/days, with cumulative
file/allocated-byte reporting, fixed cutoff and held-day reporting. Failed or
interrupted requests require inspection and explicit retry. This is not online
cleanup certification, automatic expiry activation or proof of live disk savings.

### Recycle scheduling while running

The running supervisor now dispatches the confirmed Recycle queue under its
existing lifecycle lock. Raw and optional option-snapshot deletion is limited
to four dataset/dates per pass, after managed PID/executable/storage-root,
startup environment and live feed-status checks prove the relevant writers
OFF. Recheck before unlink; use the existing archive and storage locks and
file identity/age/Keep gates. No live service is stopped. An unavailable or
ON writer is reported as WAITING_FOR_WRITERS. Once optional data is handled,
WAITING_FOR_STOP explicitly identifies the remaining candle cleanup. Existing
24-hour request TTL remains; expired requests require a new confirmation.
Inventory coalesces refresh to 60 seconds after a recorded removal (otherwise
15 minutes). This does not certify unmanaged external writers, online candle
recovery locks, or automatic expiry. Actual reclaimed space requires host
verification. Existing scope exclusions remain unchanged.

### Expanded expired-history recycle

New explicit confirmation includes expired SYN+ journals and fully expired
1D/1W/1M calendar candle partitions. Legacy requests retain their original
scope; a new confirmation can replace a legacy WAITING_FOR_STOP request.
ReadSynPlusDay uses the UTC journal day for recovery; retain every journal in
the last 30 calendar days and every pinned day. Expired journal replay is
intentionally lost. Calendar partitions are only removed when conservative
coverage bounds (2/8/32 days respectively) end at or before the cutoff and
do not overlap a Keep pin for that symbol. This may retain additional edge
calendar records. Raw/options cleanup remains online when active writers are
OFF; candles and journals still require stopped maintenance. Volume ledger,
archives, unknown paths and configuration remain untouched. This does not
prevent old backfill from recreating history, certify all recovery consumers,
or activate automatic expiry. No live host deletion is performed by CI.

### Online expired-history retirement (protocol V1)

The managed Linux supervisor launches both release binaries with
QNEXT_ONLINE_RETENTION_V1=1. Their common history Store and research
JSONLStore refuse expired writes. Calendar expiry uses conservative coverage
bounds (1D/1W/1M/3M/6M/12M); overlapping periods remain. Historical Upstox
repair clips its UTC range and skips expired candidates. Async admission
rejects expired entries and explicitly counts already queued records that
cross the cutoff; durable admission replay retires expired entries rather
than retrying forever. The last 30 UTC dates remain writable.

Expanded confirmed Recycle and single-date Remove outside the retention
window now execute while the managed runtime runs. The supervisor verifies
current deployed binary identities, and the worker checks managed PID,
executable, root and startup protocol. Python takes a nonblocking exclusive
flock on storage/.history-retention.lock; Go takes shared locks for reads
and writes near or outside the cold cutoff. Today's candle and journal
recording and recent history bypass this lock. Busy cold partitions retry
in bounded passes. Closed history caches and indexes recheck file identities;
old journal descriptors are closed at day rollover and checked before unlink.
No service stop or restart is requested by cleanup. Normal deployment may
restart updated binaries once. Legacy recycle consent must be upgraded;
manual candles inside 30 days still need stopped maintenance because
per-date tombstones are not implemented. Raw/options require writer OFF.
Expired pins, overlapping periods, volume ledger, archives, unknown paths
and recent file mutations remain excluded. A timed-out RUNNING request is
reported as interrupted with potentially partial counters, not left stuck.

Admin > Storage > Advanced retention settings > Automatically recycle expired
history daily enables the existing supervisor to enqueue one expanded cleanup
per UTC day. Explicit APPLY STORAGE POLICY confirmation and manual storage
permission are required; default OFF for migration. Disable the setting to
cancel queued automatic cleanup. This is the same worker and storage, not a
new service. Runtime policy must be validated on the host; unmanaged external
writers are not certified by the managed PID proof. Actual deletion and live
continuity require staging/host evidence after release. Exclusive 1s/5s/1m
persistence and full cross-provider/calendar reconstruction remain separate.

### Recycle dispatch visibility and retry recovery

A deployment does not itself confirm permanent removal. An existing expanded
request in WAITING_FOR_STOP or WAITING_FOR_WRITERS may be explicitly retried
with the same cutoff and cumulative counters; legacy consent is never silently
expanded. The worker reports RECONFIRM_REQUIRED for legacy waiting requests.
When optional recording remains active, eligible expired candle cleanup still
proceeds with the existing runtime protocol and cold lock; blocked raw/options
remain untouched. The automatic policy parser cannot suppress independent
manual work. The supervisor publishes bounded dispatch state and timestamp;
Admin exposes this and heartbeat age separately from the actual deletion report.
A dispatch success is not proof of deletion. The Storage overview defaults to
expired dates, displays actual counters, active recording state, and polls
pending work only while visible. Advanced recovery controls remain available.
If the host runs a stale helper, missing worker, or incompatible runtime,
the dashboard shows the missing or failed dispatch instead of claiming cleanup.
Live filesystem access and deployment verification are still required.


### Direct-market derived history and shared admission

Chart reconstruction uses the same explicit UTC instrument set as the existing
active direct-feed pipeline. It accepts independently complete finalized
buckets from bounded sparse UTC sources, refuses missing child buckets, and
keeps persisted targets authoritative. The Indian session completeness and
expiry checks remain unchanged. Unregistered provider IDs do not get inferred
UTC session policy. Source fingerprints, cache limits, and one concurrent
builder remain; distinct requests may wait up to 500ms for admission instead
of immediately returning empty. This is a read-only prerequisite, not parity
certification for disabling recording, retiring stored targets, calendar bars,
or live volume repair. No existing recording configuration or disk data changed.


### Explicit direct-feed canonical persistence cutover

An opt-in direct UTC pipeline setting separates formation from persistence.
Set `QNEXT_DIRECT_CANONICAL_FROM_UTC=YYYY-MM-DD` and
`QNEXT_DIRECT_CANONICAL_ONLY=1` in the managed runtime environment only
after verifying the source candles and restart recovery on staging. The
configured UTC day must be retained across rollback. Derived history reads
must remain enabled. Default is legacy persistence; invalid dates or
disabled readers leave writes unchanged. The existing direct pipeline
continues forming and publishing all configured intervals; finalized
ordinary 15s/30s and supported intraday minute rollups at or after the
cutover are not written. Canonical 5s/1m and selected 1s writes, explicit
corrections, degraded evidence, unsupported/direct-tick and calendar
intervals are retained. No existing files are deleted.

The chart reader fills only missing complete buckets on authorized UTC
cutover days; persisted corrections win. Retired references and invalid
paths remain excluded. Known recovered OKX volume units are preserved when
children agree; conflicting known units fail closed. Partial source gaps
remain gaps. Disable QNEXT_DIRECT_CANONICAL_ONLY for rollback while keeping
the read cutover date. /feed-status exposes the configured mode/cutover,
not a claim of host activation or source completeness.

This is a direct-market pilot, not an automatic global switch for Indian
index/SYN/SYN+ formation, collector, recovery, or historical repair. Those
writers require separate parity and a unified storage authority. Existing
retention policy and calendar history remain protected.


After #241, registered NSE/BSE historical watchlist symbols can reconstruct
independently complete intraday minute buckets with provider equity volume
and no new persistent derived files. Fractional subminute volume aggregation
now uses canonical child time order to make live and historical computations
deterministic. Previously finalized terminal buckets no longer inflate
incomplete counts across sessions. The offline retirement candidate set
includes supported 45s files; existing parity, backup and offline gates
remain mandatory. No change to live writer activation, original SYN/SYN+
pricing, physical retention or calendar-history storage is implied.

### Compressed closed-day retirement

The offline retirement worker now recognizes a sole `.jsonl.gz` partition as well as a sole plain `.jsonl` partition. A correction overlay or existing reference blocks candidate retirement. It bounds decoded bytes before certification, retains the canonical day audit, separate-filesystem backup and explicit 1s consent, and reuses compressed bytes without recompression. Backup content and physical identity are checked before the reference is published. An interrupted gzip retirement can be restored with a verified identical local gzip base and later plain correction overlay; mismatching local gzip is held. This does not enable canonical-only writes or delete existing production data.


## Admin-only process and storage evidence

Open the Market workspace, expand its technical observability panel, and
use the existing backend performance report and Download JSON action.
The report includes Linux Market Core process CPU (percentage of one
logical core, potentially over 100%), latest resident memory in bytes,
process-accounted physical read/write byte deltas, goroutine count and
the reported permanent-history/dependency/independent-recovery flags and
omitted/held record counters. Missing data remains unknown. The cached
process sample is at most one read per ten seconds when requested; no
tick-path I/O or new polling service is introduced. The backend resets
its sample window when the process identity changes. These measurements
are not host-wide utilization, filesystem allocated bytes, independent
disk verification or end-to-end browser latency. They never authorize
deletion or change runtime settings. Compare equivalent workload windows
and storage inventories before claiming a performance improvement.
