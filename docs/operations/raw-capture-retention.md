# Raw market-feed capture retention

The scheduled Market Core raw sweep is **non-destructive** until a verified
dependency and durable-candle proof is implemented. It reports files older
than the configured UTC retention window, but does not remove them.

The default age threshold remains 30 UTC days (current day plus preceding
29). `QNEXT_RAW_RETENTION_DAYS=0` disables scanning. Values 1–3650 select the
age threshold. Each startup/hourly pass is bounded by 500ms, 10,000 entries,
and 256 candidates. Only regular, idle daily files under
`storage/raw/<provider>/YYYY/MM/YYYY-MM-DD.jsonl` are considered. Symlinks,
invalid dates, mismatched directories, and recently modified files are skipped.
The existing explicit age-only PruneRawFrames helper remains for legacy
isolated tests; it is not invoked by the scheduler.

The feed-status raw_retention snapshot reports mode verification_required,
eligible_files, eligible_bytes, scanned_files, skipped_recent, incomplete,
and errors. A bounded preview is not a full inventory, and candidate bytes
are not reclaimed bytes. Storage can grow until the retention proof is
available; monitor disk headroom and use separately certified archival
procedures if necessary.

No candle, option research, futures-volume ledger, replay, strategy, or
intelligence file is changed. Existing independent verified archive and
quarantine procedures remain unchanged.

U06 exit gate: establish complete source-to-instrument dependency inventory,
validate closed-session 1s/5s/1m durable readback and provenance for required
lanes, validate recoverability of needed replay/research/volume sources,
and bind the proof to exact raw file identity before introducing verified
automatic removal. Do not equate an age-eligible file or regular-window
coverage count with deletion authorization.
