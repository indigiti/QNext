# Unified Synthetic Engine: shared processing without calculation changes

Status: first replay integration candidate; not a live cutover.

## Non-negotiable compatibility contract

Do not change either existing price formula or quote-price selection. Production
SYN already supports microprice, midpoint and LTP; SYN+ has its own existing
quote selection, wider candidate basket, expiry policy and 1-second cadence.
Even a one-sided depth book can currently produce different outputs. Do not
make them identical by changing either rule. Preserve IDs, versions, quality
thresholds, volume authority, sampling cadence and historical OHLC.

## Target

One Upstox connection, one contract lookup cache, ownership-aware union of
subscriptions, one frame decoder, one shared immutable option state update,
one processing entry point, two existing calculation results, one canonical
candle and volume infrastructure, separate per-symbol state and history.
Research storage is asynchronous and cannot block the market path.

## First slice

SharedFrameProcessor decodes a frame once, projects only production keys into
the unchanged normalizer and delivers production ticks before handing the same
decoded frame to the unchanged research hub. The two sink errors are separate.
Tests exercise the actual production assembler and SYN+ collector with a
one-sided depth example to enforce exact preservation of both price rules.
The research-only next expiry cannot enter the production normalizer.
No changes to pricing, dedupe, existing assembler, collector, or chart code.

This synchronous replay entry point is intentionally not wired into the live
connection yet. Both calculators still keep their legacy state. This is a
migration seam, not proof of performance improvement.

## Remaining work and release gates

1. Shared subscription ownership with Full/Greeks mode union, safe reference
   release, reconnect plan and provider limit verification. Preserve each
   existing basket and validate differences in data fields across modes.
2. Reuse shared option state for both calculators without changing per-output
   evaluation rules or time ordering. Compare full candidate diagnostics and
   output histories against legacy replay.
3. Single canonical candle/volume writer per symbol, preserving each output's
   sampling and futures volume authority; no competing shadow writers.
4. Bounded asynchronous research persistence with overflow, health and latency
   metrics; fault injection and deterministic replay. Never block production
   on research disk or HTTP.
5. Staging opt-in and exclusive ownership; no second SYN+ feed/HTTP bridge
   after cutover. Retain rollback to prior architecture.
6. Multi-index and adapter certification, expiry/ATM transition, reconnect,
   5s/1m/rollup parity, volume correctness and no invented candles.
7. Measure CPU, allocations, decode count, subscription count, queue lag and
   p95/p99 end-to-end latency against baseline before promoting. Green CI and
   a deployable artifact are required; live certification is separate.

No performance percentage or deployment status is asserted before measurement.
