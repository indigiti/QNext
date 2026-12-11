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
