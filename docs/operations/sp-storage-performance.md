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

## Acceptance outstanding
SP01: live physical inventory and complete active-writer audit.
SP02: live latency and queue isolation certification.
SP03: actual per-instrument 1s/5s/1m durable readback and OHLCV parity.
SP04: verify running policy and eliminate derived writes only after SP05.
SP05: shared live/full-range/calendar reconstruction, including other
providers and correction/volume parity. Existing reader is limited.
SP06: verified raw/research/derived removal and actual reclaimed bytes.
SP07: centralized cutoff enforcement across writes, reads, repairs,
backfill, archive references, keep pins and active writers; exchange-aware
scheduler. Test restart recovery and prove expired data is not recreated.
SP08: measure compact encoding and safe historical compression.
SP09: verify async persistence, durability, saturation and recovery.
SP10: concurrent multi-application cache/subscription certification.
SP11: minimal sufficient SYN+ journal and volume-ledger recovery.
SP12: date-scoped preview/cleanup, daily growth and actual results.
SP13: measured baseline and post-change CPU/RAM/disk/latency.
SP14: exchange, SYN/SYN+, Vela, Pine and Indie tests (Indie source only
until a supported compiler/runtime is certified).
SP15: exact-head CI, merge, verified DigiOps artifact, staging acceptance.

No destructive storage operation is performed by this PR. Do not report
disk savings or successful expiry based on inventory, fixture tests or CI.
