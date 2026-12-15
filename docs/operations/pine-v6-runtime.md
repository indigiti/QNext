# Pine Script v6 Runtime

QNext supports file-backed Pine Script v6 custom indicators and strategies in the chart workspace.

## Runtime

The workspace registers `@luxalgo/vela-pinets@0.3.6` with Vela `0.11.2` using `PineWorkerEngine`. Pine source therefore executes off the browser UI thread while consuming the same canonical QNext bars used by native indicators.

The runtime stack is:

`QNext bars -> VelaWorkspace -> PineWorkerEngine -> PineTS -> plots/trades`

Pine scripts do not execute inside Go Market Core, PHP Ops, or the broker/feed process.

## Admin workflow

Open **Admin -> Custom Indicators** and choose **+ Add Pine Script**.

Required fields:

- Name
- ID
- Kind: `Pine Script v6`
- Source beginning with `//@version=6`
- An `indicator(...)` or `strategy(...)` declaration

Enabled scripts are published by `/qnext/api/v1/indicators/` with `language: "pine"` and appear under **Indicators -> QNext**. Editing, enabling, disabling, and deleting are file-backed operations and do not restart Market Core.

The admin API caps a Pine source file at 256 KiB.

## Licensing boundary

`@luxalgo/vela-pinets` and `pinets` are licensed **AGPL-3.0-only**. Vela itself remains Apache-2.0.

QNext deliberately keeps the Pine runtime dependency in `apps/workspace`; Market Core and the native QNext indicator implementation do not import PineTS. Deployments that distribute or provide network access to the AGPL-covered runtime should satisfy the applicable AGPL source-offer and notice obligations.

Upstream source:

- https://github.com/LuxAlgo/Vela-pinets
- https://github.com/LuxAlgo/PineTS

## Validation

CI verifies:

- Vela and PineWorkerEngine runtime parity
- workspace TypeScript build
- Pine manifest publication from the deployed public/private directory layout
- Ops API Pine v6 persistence and rejection of non-v6 source

Runtime compilation errors in a pasted Pine script are surfaced by the Pine engine when the user adds/runs the script on a chart.

## MTF refresh consistency policy

The workspace applies a fresh-snapshot execution policy to Pine scripts with
`// @qnext-confirmed-mtf-recompute` and to legacy admin-managed copies of
`Trinity MidPoint ATR Ribbon` containing a `request.security()` call. Other
scripts continue normal incremental streaming. User-selected timeframes and
Pine inputs are passed through unchanged.

Snapshots run on a new chart candle, changes to the immediately preceding
candle, changed history edges/count, and history completion; the upstream
engine handles input updates and coalesces in-flight worker runs. Ordinary
forming-candle ticks do not trigger full-history recalculations. Consequently
the opted-in ribbon updates at chart-bar cadence rather than tick cadence.

This policy does not rewrite Pine `request.security()` lookahead or offsets,
nor guarantee non-repainting semantics for developing HTF candles. Compare
closed-bar plots with identical input settings, warm-up history, and OHLCV
revisions before declaring refresh parity. The live deployed Pine script is
admin-managed and may require its own confirmed-HTF expression correction.


## Coordinated acceptance gates

The packaged browser lab exercises both worker (production default) and
main-thread (diagnostic) Pine execution against deterministic confirmed 5m
secondary data on a 1m primary chart. Compare 100 finite HTF and EMA
points before and after a changed secondary fixture in separate browser
contexts. This is historical packaged-runtime evidence, not proof of
persistent live-worker correction delivery or renderer-level deltas.

The host-local chart acceptance probe accepts repeated `--derived`
arguments for 10s, 15s, 30s, 45s, 2m, 3m, 5m, 10m, 15m and 30m. It
checks whole session-relative buckets and canonical OHLCV rollup parity.
An interval with no whole bucket in the declared 2–30m window is
INCONCLUSIVE. It does not certify archive restore, production latency,
disk savings, or authorize storage retirement. Keep independent storage
and recovery gates intact.

Direct exchange/provider directory management routes to the existing
symbol workspace and feed editor. Candidate providers without supported
adapters remain candidates. No entitlement or live availability claim
follows from saved configuration.


## Persistent worker correction acceptance

The Q2 browser gate now builds a separate test-only Vite fixture and
exercises one real Pine Worker session through initial history, forming
tail, append, old primary correction and idle secondary correction.
Reference plots come from a fresh in-process PineEngine snapshot.
Already-subscribed correction events wake the session via a coalesced
microtask; no new market subscriptions are opened. Because the upstream
worker routes secondary fetches through a shared callback, worker
invalidation deliberately remains conservative across symbols. Sessions
remove their correction listener on stop. This fixture does not certify
production throughput or corrections on streams not delivered to the
browser.

Vela 0.11.2's native applyPatch replaces the complete series arrays.
Sending only a changed tail would truncate historical geometry. The
existing full-model delivery contract remains intact; genuine partial
series replacement requires an upstream renderer/orchestrator change
and separate numerical and visual acceptance.

Live Vela time chrome uses the uncached server_time_ms from the existing
timeframe endpoint through clockCorrection.setServerTimeSource. Vela
owns its resync and retry cadence; historical Indicator Lab is unaffected.


## Native changed-range delivery and bounded GPU overlay

QNext's native Adaptive EMA declares live streaming and uses the shared
provider history-revision fence for ordinary unchanged-window forming
ticks. Input edits, backfills, corrections and unknown callers retain exact
prefix verification. Complete models remain immutable.

The pinned Vela 0.11.2 build adapter modifies only the verified distributed
model-to-value-patch function. Native deliveries carry a non-enumerable
identity-fenced changed range; unchanged lanes are omitted and changed
lanes retain their complete immutable array references. The native renderer
replaces these references in constant time, so no historical series is
truncated. Other engines and mismatched delivery tokens keep the upstream
full scan. Vela still schedules a normal light repaint: this is changed-range
patch construction, not a claim of partial GPU buffer uploads or measured
frame latency. Future Vela upgrades fail the build until the adapter and
contract test are reviewed.

The optional CaliCells empirical reversal-probability heatmap uses the
public Vela heatmap renderer (automatic WebGL2 / canvas fallback), up to 400
verified readings, actual close prices and explicit bar-end boundaries.
It never paints an unobserved reading or bridges a market-session gap.
The original CaliCells candle visualization remains unchanged.
