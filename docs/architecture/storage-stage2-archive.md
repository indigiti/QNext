# Storage lifecycle stage 2: option snapshot archival

The deployed inventory measured 161.5 GB research of 177.4 GB private-root
allocated storage. Do not assume all research is option snapshots. First
review the dataset breakdown introduced in stage 1.

## Scope and protection

The archive utility is a manual, single-day operation on
storage/research/options/{1s,15s}/YYYY/MM/YYYY-MM-DD.jsonl only.
The separate synthetic/1s recovery journal, canonical 5s/1m and other
market candles, futures volume ledger, raw captures, model data and
unknown datasets are excluded. It does not modify any pricing formula.

The 15s-only option capture setting is opt-in. Check option research
consumers before enabling it; it does not alter SYN+ evaluation.

## Operator workflow

Use the deployed private-root path. Run during off-session maintenance
at low I/O priority. Start with one day at least seven UTC days old;
the original must also be idle for at least 24 hours. Ensure sufficient
free space for a temporary compressed copy. Do not bulk-delete.

    ROOT=/actual/qnext/private/root
    python3 "$ROOT/deploy/qnext-research-archive" "$ROOT" plan 1s 2026-10-01
    nice -n 15 python3 "$ROOT/deploy/qnext-research-archive" "$ROOT" archive 1s 2026-10-01
    nice -n 15 python3 "$ROOT/deploy/qnext-research-archive" "$ROOT" verify 1s 2026-10-01

Archive keeps the original, writes an atomic no-clobber gzip and SHA-256
manifest in storage/research-archive/options, and verifies decoded bytes.
It will temporarily increase disk use. Copy the archive AND its manifest
to a separate backup filesystem and verify that copy before retirement.

Retirement is not transparent to current JSONL readers. Certify that the
selected day is not required by any online or research consumer, and
stop all writers, readers, scheduled intelligence/research jobs and
deployment/restart automation for the maintenance window. The tool checks
the desired-state file and known runtime PIDs, but that is not proof that
every external consumer is stopped. Do not use the confirmation flag as a
substitute for this operational certification.

    python3 "$ROOT/deploy/qnext-research-archive" "$ROOT" retire 1s 2026-10-01 --offline-confirmed

Retirement verifies the original and archive again, checks allocated
space savings, and removes only the exact selected source. Restore is
lossless and refuses to overwrite a live file:

    python3 "$ROOT/deploy/qnext-research-archive" "$ROOT" restore 1s 2026-10-01 --offline-confirmed

For nested/versioned deployments use the active payload's deploy helper
with the persistent private root as its first argument. The tool does not
start or stop services. No automatic research deletion is enabled.

## Release and migration gates

- Run unit tests, CI and deploy verification. Confirm one real archive,
  SHA-256 and byte-for-byte restore on a closed-day fixture before
  retiring any server data.
- Measure actual compression using one representative closed day; do not
  assume a compression ratio or claim savings until retirement is measured.
- Canonical candle persistence is unchanged. Higher-timeframe storage
  reduction requires a compatible historical read path, complete
  source coverage and OHLCV/session parity certification. Do not remove
  derived candle files just because a lower timeframe exists.
