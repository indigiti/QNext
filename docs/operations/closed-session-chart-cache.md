# Closed-session chart range cache

The range reader now reuses bounded immutable decoded history for 5s, 15s,
30s and 1m closed-day chart requests. The existing sorted slice provides
binary-search range selection. At most eight cached days/series and 32,768
records are retained per Store, with a one-minute TTL and file identity
checks on every hit. One optional cache build may execute at a time.
Contended, unsupported, oversized, absent, changed or retired-reference
files use the established disk reader. Current-day caching is unchanged.

This is an in-memory decoded index, not a new persistent storage format.
No migration or deletion is performed. Cold reads still decode/validate
records. Measure cold and warm latency, memory and revision consistency
against representative staging history before claiming a speedup.
1s history, moving Vela windows beyond the current chart cap, automatic
session prefetch and actual staging history availability remain separate work.
