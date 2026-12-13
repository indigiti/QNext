# CF01: canonical candle baseline audit

Baseline: 4469231de7003e8a66198493f57a8051a0420ee4.

## Findings

- The Go engine supports 1s, 5s and 1m. The default market configuration does not explicitly include 1s or 5s; the pipeline injects 5s for minute formation. Inspect deployed configuration before assuming 1s recording is enabled.
- Live 15s, 30s and 1m are derived from 5s. Higher minute/hour bars use 1m. 10s and 45s currently follow separate direct paths; historical reconstruction supports 10s but not 45s. Do not suppress persistence without parity.
- Upstox minute recovery cannot restore exact second-level movements. SYN/SYN+ volume repair and source expiry semantics must remain intact.
- Closed derived retirement is gated by backup and reader certification. Canonical histories remain protected.
- The optional NSE minute watchlist is capped at 12; replacing this requires provider-capacity testing, not just a larger constant.
- OKX direct pipeline currently enables 5s and 1m, not live 1s formation. Other adapters require explicit certification.

## Read-only diagnostic

On a stopped service or consistent copy of historical storage, run the market-core binary:

```sh
qnext-market-core --audit-canonical-day /absolute/private/storage NSE:NIFTY50 2026-12-10
qnext-market-core --audit-canonical-day /absolute/private/storage QNEXT:NIFTY-SYN+ 2026-12-10
```

Use actual configured canonical instrument IDs. The diagnostic reads latest-revision finalized history through the existing Store, reports regular-window coverage, invalid and degraded bars, carry-forward counts, and compares complete 1s→5s and 5s→1m OHLCV windows. Provider, synthetic version, source expiry and volume source mismatches are reported as pair mismatches. Missing lanes do not compare. OKX uses the existing UTC day policy; NSE/BSE/QNEXT use existing session and source-expiry rules. This is not a holiday or special-session calendar validator, and gaps in sparse data are not automatically errors. The CLI rejects current/future UTC days. It does not start the feed, modify configuration, delete files or authorize retirement.

## Next gates (CF02–CF12)

1. Run the audit for every enabled core instrument on representative closed regular and expiry sessions, and inspect actual 1s/5s/1m configuration.
2. Validate session, carry-forward, late ticks, restart durability, synthetic pricing and futures volume repair. Investigate each discrepancy; do not manufacture missing second candles.
3. Certify full-range derived history reads and recovery before changing live persistence; retain calendar bars and unsupported resolutions until certified.
4. Introduce provider-capacity-aware per-symbol collection profiles and explicitly test the historical-only minute lane.
5. Validate compression, external backup/restore, reader compatibility, I/O and latency on staging before any destructive marker is enabled.
6. Publish compact configuration and integrity telemetry for the future dashboard. No UI redesign belongs in CF01.

No synthetic formula, default timeframe, retention policy or live persistence behavior changes in this audit.

## Coordinated CS01–CS15 migration — evidence-first prerequisites

The Store now reports successful physical append counts and encoded bytes by canonical, derived candidate, protected correction/degraded, independent seconds, calendar and unknown classes. Existing direct-feed omission uses the same classification. This is observation, not a new omission authorization. The Indian live/recovery/repair writers remain unchanged until measured source parity permits a shared cutover. Report counters reset on process restart and do not measure allocated blocks or pre-existing inventory.

`QNEXT_INDIAN_DERIVED_READS_FROM_UTC=YYYY-MM-DD` optionally enables read-only mixed/sparse reconstruction for explicitly configured live NSE/BSE/SYN/NIFTY-SYN+ identities. Complete buckets only, existing records win, retired references remain authoritative, no write activation. Off by default. This does not fill gaps with fabricated data.

`QNEXT_SYN_PLUS_COMPACT_JOURNAL_FROM_UTC=YYYY-MM-DD` optionally omits repeated per-strike candidate arrays from the shared research journal while preserving all snapshot summary fields and the full live callback. Use a new UTC day, only after checking research consumers and restart compatibility; do not switch format within a day. Existing journals remain readable. Not a checkpoint or authorization to remove price/volume journals. Off by default.

Cleanup terminal status now distinguishes COMPLETE, COMPLETE_WITH_HELD and NO_ELIGIBLE_DATA. New destructive verification requires no held candidates; previously completed reports with held files are not valid authorization. Existing jobs retain their original per-file safety checks.

Remaining mandatory gates: shared writer suppression/repair and correction cutover, independent 10s/45s parity, mandatory 1s profile where supported, compact restart checkpoint, calendar-history decision, revision-aware full parity and host inventory, maintenance scheduling/backup verification, physical retirement, and comparable live performance measurement. No storage deletion or new write cutover in this prerequisite change.

## Canonical second formation and reader authority follow-up

The opt-in `QNEXT_CANONICAL_SECOND_ROLLUP_PREVIEW=1` routes 10s and 45s formation through the existing 5s rollup in the shared Indian cash/SYN pipeline. It requires canonical 5s if either interval is configured. Existing configurations, direct feeds, SYN+ recovery, and storage omission rules are unchanged by default. Both second intervals still persist, even under derived-only persistence. Compare replay and live closed-session OHLCV and provenance before expanding or suppressing writes.

The derived reader now obtains its persisted target snapshot after bounded source reconstruction and rechecks target authorization once per UTC day during the merge. A target repair committed during reconstruction therefore wins, including on a mixed cutover day; legacy target authority is retained. This is not a transactional snapshot across source and target partitions.

Neither change authorizes physical retirement, journal removal or production activation. Full CS01–CS15 gates remain required.

## Canonical recording and durable repair follow-up

`QNEXT_CANONICAL_RECORDING_PROFILE=1` adds 1s, 5s and 1m to configured Indian live formation at startup without removing other frames, changing chart selections, or overriding explicit 1s exclusions. This is an opt-in recording profile, not a canonical-only persistence switch. Direct feeds and historical-only watchlist policies remain unchanged.

Manual and gap repair now batch same-partition durable writes (up to 128 records) when supported, while retaining legacy single-record compatibility. Counts reflect acknowledged writes. Volume-only canonical minute reconciliation triggers the same higher-interval rebuild as a price change. Intraday repair preserves consistent explicit volume provenance and can correct missing labels without duplicate revisions. SYN+ restart groups existing required durable writes into bounded same-partition batches and still validates the full current-day journal before publication.

These changes reduce recovery write operations and address CS02, CS05, CS06 and CS07 prerequisites. They do not suppress derived records, introduce a compact restart checkpoint, authorize deletion or prove universal CS01 parity. Existing source journals and correction records remain protected.

## Shared durable omission preview (CS01)

The optional `QNEXT_INDIAN_VERIFIED_OMISSION=1` uses the common Store append boundary for synchronous, asynchronous and recovery-batch writers. It requires the Indian derived-read UTC cutover, explicitly scoped live cash/SYN identities and an existing rolling intraday retention policy. It does not enable retention. SYN+ remains excluded until exclusive writer and restart parity are established. Defaults remain unchanged.

Only an otherwise eligible finalized derived candle with exact OHLCV, finality and provenance parity against bounded, successfully appended canonical children can be omitted. Fresh locally owned source partitions are tracked with at most 16 recent 5s and 256 recent 1m records per scoped identity (maximum 32 identities). External changes, existing source partitions after restart, missing evidence, old days, protected revisions, independent second lanes, calendar data, existing target partitions and mixed/unproven batches retain normal persistence. No per-target historical scan is performed. The current target cache observes only candidates actually persisted. Physical write audit counts remain separate from omission counters; the async writer's existing write counter acknowledges processed records, not necessarily disk records under this preview.

This deliberately conservative preview can reduce fresh-session duplicate writes without deleting any existing file. Preserve the derived-read cutover during rollback; do not activate before staging parity, reader compatibility, single-writer verification and retention checks. This is not universal canonical-only persistence or permission to retire historical records.

## EA independent audit, stage 1 safety hold

The derived reader now surfaces source read/reconstruction failures and bounded admission timeouts as explicit errors instead of successful empty or partial history. One retry is allowed for a changed source identity. Same-key waiters receive the completed build outcome. The chart API maps reconstruction errors to HTTP 503 with a stable error code. Genuine absent partitions and independently incomplete buckets remain nonfabricated. This does not yet establish a durable dependency inventory for previously omitted buckets.

The Indian verified-omission activation request is deliberately held at startup until revision-aware dependencies, restart and canonical retention contracts are certified. Existing read cutovers are preserved; all new Indian cash/SYN finals remain durable. Existing direct-feed policy is unchanged by this hold. No cleanup is authorized.

The live history writer no longer refreshes disk fingerprints for locally owned current-day series whose warm readers never use those fingerprints. External SYN+ cache freshness checks remain intact.
