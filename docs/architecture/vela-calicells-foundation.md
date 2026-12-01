# Native Vela CaliCells — foundation (not certified)

Scope: register an experimental price style inside Vela's existing style picker using the pinned 0.10.14 public plugin SDK. No new toolbar, framework, broker connection, storage, or candle mutation. Standard charts remain the default. The renderer uses a native layer, clips to the price pane and iterates only the visible bars; no animation loop or network request.

The current Intelligence Prediction schema offers UP/DOWN/FLAT probabilities, not expected return or reversal probability. Accordingly this foundation draws actual OHLC and explicitly reports unavailable readings. The optional layer data contract is not connected to a live source. It does not claim to implement the original CaliCells forecast method. Do not merge/deploy as a finished predictive feature.

Next gate: define versioned, immutable instrument/timeframe/horizon/model reading contract with as-of/availability timestamps, expected return, calibrated reversal probability, and quality. Certify a read-only downstream provider and replay cutoff before wiring the layer. Missing/expired/invalid readings must remain absent; no inferred reversal odds. Decide exact display semantics and preserve canonical series for indicators, drawings and replay. Verify persistence, mobile rendering, style switching, no extra subscriptions, browser resource and release-size budgets.

Footprint and combined chart styles remain blocked on shared trade-event provenance, side/price/quantity capture, and aggregation/recovery certification. Upstox observed updates are not complete executions; synthetic futures proxy must not be painted as native SYN+ trades. Reuse existing VPVR only with explicit OHLCV-estimate labeling, then add trade-based profile when native data is certified.

References: https://github.com/LuxAlgo/Vela/blob/v0.10.14/docs/contributing/plugin-sdk.md and https://github.com/zadescoxp/calibrain-harness/blob/master/web-next/components/CaliCells.ts (concept reference; independently implemented).

## Stage 2 research primitives

The empirical reading estimator is research-only, uses non-overlapping prior outcomes with explicit availability timestamps, and withholds below 30 samples. It is not a trained or calibrated forecast and is not wired to the chart. OKX normalized ticks preserve executed trade ID and side (unknown remains unknown). A bounded snapshot profile kernel computes volume at price, known delta, unknown quantity, POC and contiguous observed-row value area for identified executions. It is not yet subscribed, persisted, or exposed through API; completeness and reconnect coverage remain mandatory. No native footprint/combined menu registration until the data service exists. No Upstox or synthetic feed changes.

## Stage 3: captured execution footprint preview

A bounded in-memory capture on existing OKX direct-feed observation supplies a read-only market-core endpoint and same-origin proxy. Native Vela Footprint style requests only while active, at most every five seconds per active chart. Captured quantities are actual observed executions; coverage is always PARTIAL, including after reconnect or restart. Unsupported symbols/replay and missing data show real candles only. Profile displays visible captured totals, not full session volume; known delta excludes unknown side. No persistent or gap-recovered order-flow history, no synthetic price mapping, no certified model data yet. Release verification now includes workspace, market-core and Intelligence source changes. Full feature gate remains open.

Stage 3 also registers a combined style using the same captured-footprint engine. It explicitly reports missing CaliCells readings until the model service is connected. Native chart settings persist through Vela; indicator template integration is still pending. The status warning cannot be hidden when model data is missing.

## Opt-in empirical reading publisher

The existing operations supervisor can publish one configured instrument/timeframe per reconcile using Python Intelligence and canonical finalized bars. Copy the disabled example to the private config directory and explicitly enable `publish_research` to publish the dedicated non-private research snapshot. The worker uses a 1,500-bar bound, 20-bar features, disjoint horizon windows, at least 30 training and 15 held-out observations, same direction/regime/provider, contiguous quality-checked windows, actual inference availability timestamps, and an observed holdout Brier score. These are empirical terminal-reversal frequencies, NOT calibrated production probabilities. No historical live predictions are invented; only actual observations are persisted, at most 400 per target. This one-shot supervisor cadence is not guaranteed to sample each 5-second bar. No new market-data connection or automatic trading/model promotion. The live/staging gate remains open.

## Native chart integration

CaliCells and combined use one renderer and the opt-in reading provider; origin OHLC mismatches withhold corrected readings. All three chart styles are native Vela entries. A captured-volume-profile native indicator (visible range, partial), chart-style POC/VAH/VAL controls and an empirical CaliTrend indicator (signed continuation score, no trade signal) share bounded cached requests. Replay performs no current-data fetch. The existing Vela workspace persists chart-style settings. Native indicators can use existing indicator templates; separate chart-style preset support remains pending. Real live/reconnect/coverage and browser performance certification remain outstanding.

Native chart-style presets now use the existing indicator template store with a whitelisted optional CaliFlow style/settings patch. Existing indicator-only templates remain compatible. Applying a preset retains the active market, timeframe, drawings and unrelated chart appearance. Research and partial-coverage status labels cannot be hidden; the settings toggle hides details only.

## Indian-market reference lane

Successful existing Upstox futures-proxy volume-ledger writes now also feed the bounded reference capture and retain optional observed source LTP for new ledger records. Native and reference capture share one aggregation kernel. The synthetic/spot API resolves the configured underlying volume alias and exposes actual source contract identity, estimated volume at observed futures price, and unknown side only. Rollover across source contracts withholds the reference. The Vela renderer uses an independently labeled reference-price inset, not synthetic-axis footprint cells. No price formula, canonical volume logic or extra broker subscription is changed. Old ledger rows do not gain prices retroactively; persisted order-flow history retrieval is not implemented. Feed-status telemetry includes capture acceptance, drops and evictions. Both capture lanes are partial.
