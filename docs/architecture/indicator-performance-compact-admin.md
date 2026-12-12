# Indicator performance and compact operations console

Base: PR #275 / 48b85eef2885bdfd463da45b1e3c9e59090d31c6.

This increment removes duplicate canonical 5s injection and its observer, groups 1s/5s/1m formation controls ahead of collapsed advanced intervals, and moves chart visibility to Settings. It preserves existing controls, versioned writes, runtime apply, historic repair and chart compatibility. Shared specialist cards use flat styling without sidebar blur. No persistence, retention, provider or formula changes. The advanced formation controls remain necessary until certified canonical-only reads and live rollups exist.

Native Adaptive EMA now builds diagnostic plot arrays on demand and computes fill colors once per execution. Lazy context uses immutable calculation output and model timestamps rather than mutable live bars. Stop releases cached context. Pine stays on its existing worker and MTF scheduler; Indie remains source-only. No runtime dependencies or release-budget increases.

Open acceptance: IP01–18 profiling and parity, Pine compilation and execution reuse, worker lifecycle/concurrency, HTF corrections, Vela incremental output API, shared indicator math, Indie runtime licensing and parity, browser CPU/heap and first-display benchmarks; all-page authenticated visual review; per-symbol canonical storage audit and safe derived retirement. Benchmark cold/warm 1s/5s/1m, 1500–12000 bars, 1/2/4 panes and exact closed signals. No performance improvement claim without measurements.

Second increment: identical live native OHLC/time inputs skip redundant full model emission (volume-only changes do not affect this formula); explicit input changes, revisions, and completion still emit. Model input values are copied. Concurrent catalog reads share only the in-flight request, not stale cached content. Derived history cache retains at most 32768 records and 16 entries; existing file identity and quality gates remain. Packaged browser fixtures check route ownership across the existing 21-page navigation and relocated candle/chart settings. These checks are not authenticated staging visual or live performance evidence.
