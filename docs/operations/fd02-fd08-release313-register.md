# FD02–FD08 integrated acceptance — release #313 baseline

Candidate PR #350; source baseline 9cd02b9eeb6b. Status is evidence-based,
not a declaration of production completion.

| Work package | Current source evidence | Remaining acceptance |
| --- | --- | --- |
| FD02 | Opening freshness reset; recovery rejects non-prefix order; canonical recovery preflights existing finals and writes children first | Exact-head replay and live 1s/5s/1m parity |
| FD03 | Raw capture records admission time, independent persisted count and errors; nonblocking capture remains diagnostic | Verify continuous normalized tick ingestion, drops and outage recovery on host |
| FD04 | Existing permanent dependency omission requires explicit marker, proven children and correction parity | Host inventory, activation, revision parity; no deletion or forced cutover |
| FD05 | Existing fd-final-reconciliation.md documents legacy PR dispositions | Recheck exact remaining diffs and close only fully superseded branches |
| FD06 | Shared future/stale watermark guard for Indian and independent feeds | Authenticated Admin and live readiness acceptance |
| FD07 | Existing performance baseline workflow; capture remains bounded | Compare CPU/RSS/disk/tick latency on identical workload |
| FD08 | Exact-head CI and release gates | All source and operator gates, then merge and release |

Raw capture is not a lossless tick journal: queue overflow is explicitly
counted and does not block live normalization. Persisted counts successful
file write and close, not fsync durability. No production configuration,
retention, credentials or historical candles changed.

Legacy PRs #60, #61, #64, #105, #121, #202, #205 and #234 remain open.
Do not wholesale merge them or restore retired Strategy Lab/Intelligence.
Use the earlier reconciliation register as a starting point, not proof of
current branch equivalence.
