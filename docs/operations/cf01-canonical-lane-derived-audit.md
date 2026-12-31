# FIN03–FIN04: derived history acceptance

The extended audit is an offline source-tree test tool, not part of the
production binary. This preserves the existing release size budget and the
original three-lane CLI. From services/market-core, on a consistent copy:

    QNEXT_AUDIT_ROOT=/absolute/private/storage QNEXT_AUDIT_INSTRUMENT=QNEXT:NIFTY-SYN+ QNEXT_AUDIT_DAY=2026-12-30 go test ./cmd/qnext-market-core -run '^TestOperatorDerivedDayAudit$' -count=1 -v

The JSON report checks all 15 supported derived intervals with the existing
revision-aware equivalence contract. Empty history never certifies. A passing
Go test indicates the diagnostic ran, not that every row has parity=true.
Inspect each row. No deletion, fabrication or activation is authorized.
Use a consistent copy or stopped service; reads are not transactional.
Without QNEXT_AUDIT_ROOT the operator test skips during normal CI.
