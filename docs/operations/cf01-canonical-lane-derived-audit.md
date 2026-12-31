# FIN03–FIN04: derived history acceptance

On a consistent, read-only copy of closed history:

    qnext-market-core --audit-canonical-day /absolute/private/storage QNEXT:NIFTY-SYN+ 2026-12-30 --derived

The opt-in extension checks all 15 supported intraday derived intervals against
5s or 1m sources using the existing exact historical equivalence contract,
including revision, correction and sequence. Empty history never certifies.
Missing existing targets and missing source children are separately reported.
This is a parity diagnostic, not an activation marker. It may hold otherwise
legitimate independently generated or previously retired targets. Inspect each
case; do not delete or fabricate records to satisfy the report. Use a stopped
service or consistent snapshot because reads are not a cross-partition transaction.
Calendar bars and live provider qualification remain separate gates.
