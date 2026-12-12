# QNeXT Admin operational foundation (AD01–AD06)

Baseline: main a76c147b631dfc9253fca1ba96accf85a9c0efc4 (#237).
No new backend, frontend framework, chart engine or market-feed service.

## AD01: route and ownership inventory

| View | Current owner / action | Required next certification |
|---|---|---|
| dashboard | system-flow / universal overview; route shortcuts | incident/action centre, freshness |
| runtime | OpsController / ServiceControl / supervisor | command receipts; direct mode and live host tests |
| directory | universal-market-directory | distinguish candidates, configured, live |
| providers | same directory | provider capability and routing |
| symbols | directory, instrument-search, direct-feed-editor | selected adapter capacity and active parity |
| routing | secret form, config editor | typed edits, provider activation evidence |
| sessions | SessionPolicy | effective dated rules and activation |
| pipeline | system-flow | instrument-specific end-to-end evidence |
| market | main, observability, 5s health | coalesced subscriptions and health |
| candles | main, history-repair API | repair progress and recording/display separation |
| storage | StorageDays / existing retirement worker | physical deletion, online recording continuity |
| synthetic | syn-plus-panel / Market Core and PaperProxy | SYN/SYN+ distinct health; paper isolation |
| indicators | main / catalog | PineTS / Indie source-only parity |
| lab | IntelligenceLabControl | request ID and terminal result |
| intelligence | IntelligenceControl | request ID and terminal result |
| jobs | operations-evidence | read-only job evidence; not a scheduler editor |
| audit | AdminAudit | API response vs verified execution evidence |
| diagnostics | main / OpsController | bounded, redacted and scoped evidence |
| releases | ReleaseCatalog / DigiOps | staged vs direct capabilities |
| settings | workspace settings / config | revision safety and active defaults |
| security | Auth / admin-access | session/recovery regression |

All 21 canonical pretty routes are materialized, alongside three legacy
aliases. Existing route IDs and specialist controls remain. This inventory
is not an exhaustive per-button browser certification.

## AD02: release identity

Prefer staged current release helper/binary paths over older root copies;
explicit QNEXT_OPS_HELPER is preserved. Updated stable staged helper
delegates to the active script. Cron publishes SHA-256 of its executing
helper and observation time. Admin compares it to its selected helper.
A matching hash is helper identity evidence, not proof that the full
release or every service is running. Existing stale cron copies may need
a host-side migration; no remote filesystem access from CI.

## AD03: command result contract

Extend existing cron command channel, not a second queue or worker.
The PHP submit path writes a bounded request receipt with an ID and
QUEUED state under the command lock; pending requests cannot be replaced.
The supervisor claims it, releases the command lock before spawning,
records RUNNING, and verifies the target service state before SUCCEEDED
or FAILED. Restart checks new PID and current executable/health. This
does not certify provider readiness; /ready and market feed health remain
separate. Stale receipts show UNVERIFIED after five minutes; do not
infer success or replay automatically. Direct mode still reports a
command return, not a tracked receipt. Other domains retain their
existing operation contracts until migrated. No global job database.

## AD04: configuration integrity

One transaction lock covers market config reads/seeding and scoped
read-modify-write operations. Browser JSON editor and workspace settings
use a revision snapshot and reject stale replacements. Other legacy raw
programmatic callers remain compatible; they do not gain optimistic
revision checks unless they use the envelope. Scoped saves serialize but
same-field stale edits, independent secrets/indicator/policy stores and
cross-process external config writers still require wider migration.
No existing configuration or default chart engine changed.

## AD05: request client

Intelligence, Lab and SYN+ Admin requests reuse OpsAPI. Default timeouts
are 15s for reads, 45s for mutations, 135s for existing 120s historical
repair request. No blind mutation retries; existing auth behavior
preserved. Auth gate and remaining raw clients not yet migrated.

## AD06: polling

The shared scheduler gates reads by selected view and document visibility,
refreshes on entry, and avoids overlapping scheduled reads. Runtime,
Quant and Lab use it. Other existing panels remain on their scoped
refresh implementations; no claim of eliminating all hidden requests.

## Release gates

Exact-head CI, syntax and smoke tests, route build, release and performance
budget verification, followed by authenticated staging testing of runtime
receipts, configuration conflicts, storage worker execution and live
market continuity. Remaining AD01–AD06 gaps and AD07–AD15 are not
certified by this increment. Do not redesign Vela or change SYN/SYN+
calculations. Preserve existing auth and DigiOps deployment structure.

## Reconstruction continuation (AD07–AD15)

- AD01: 21 route inventory and route packaging; exhaustive per-control inventory still open.
- AD02: selected helper and binary identity, flat deployment pointer precedence fixed;
  live cron migration and end-to-end release parity remain unverified.
- AD03: tracked runtime commands and a common read-only view of existing
  runtime, storage, repair, Quant and Lab receipts; other domain command
  submission and execution contracts remain distinct.
- AD04: revision-checked full config, workspace, active-market, candle and
  chart settings in the browser; independent stores and legacy clients remain.
- AD05: shared client for migrated panels; auth gate/recovery and other
  specialist fetchers remain separate. No mutation replay on timeout.
- AD06: shared visibility-aware scheduler for Runtime, Quant, Lab, Storage,
  market overview, SYN+, observability and canonical health; storage polling
  uses a lightweight receipt and scans only after progress changes. Editors
  load on route selection; several specialist polling paths remain.
- AD07: eight collapsible workspace groups using existing route IDs and
  controls. Existing CSS layers and DOM mounting architecture are not fully
  consolidated.
- AD08: existing market/direct-feed management preserved; no claim of new
  universal exchange or provider activation. Unsupported catalog entries are
  not actionable.
- AD09: revision-checked recording/display forms, lightweight cleanup receipts
  and existing repair controls; exclusive 1s/5s/1m persistence and actual
  physical online deletion remain separate host certification requirements.
- AD10: SYN+ shared API and scoped refresh; no pricing or feed change.
- AD11: existing indicator library and intelligence panels preserved, scoped
  reads and common job evidence; specialist workspace reconstruction remains.
- AD12: Command Centre links to runtime and job receipts; operations view links
  to the owning controls; direct release controls gated by capability.
  Audit remains API response evidence, not a full execution audit.
- AD13: CSRF delegation, stale config and actual shell receipt tests; broader
  security review pending.
- AD14: packaged Chromium fixture checks all routes and selected actions,
  including restart queue/completion, direct-deployment disabled controls
  and confirmed Recycle without Stop. Test-only Playwright dependency.
  This is not full live end-to-end coverage of every action.
- AD15: exact-head CI, existing size/performance budgets and authenticated
  staging evidence are release gates. No live deployment claimed.

All changes remain on PR #270 pending CI. No host actions are performed
by the browser fixture; actual backend behavior is tested separately.


## Follow-up on release #238 (AD01–AD09)

This increment preserves the #238 navigation, Go engine, Vela, and provider adapters.

- AD01: re-audit the command, config, indicator, directory, repair and cleanup paths.
  The Admin routes retain their existing ownership. Full per-button authenticated
  host execution matrix remains required.
- AD02/AD03: direct and cron lifecycle commands use the same verified shell
  function. Direct PHP calls publish a persistent receipt. Legacy direct helper
  exits without a verification marker remain UNVERIFIED. Runtime and confirmed
  history cleanup are dispatched before optional intelligence jobs. Long
  intelligence tasks can still occupy the lifecycle lock; migrating them safely
  requires separate worker ownership and retention coordination.
- AD04: secret transactions and indicator catalog seeding/CRUD are locked.
  Indicator edit, toggle and delete requests carry the revision the operator
  saw; legacy programmatic callers remain compatible. Market/candle/chart
  settings save separately from explicit activation in System Health.
- AD05/AD06: common default browser transport joins simultaneous status,
  feed-status, storage-operation and history-repair reads only. No response
  caching or mutation deduplication. Mutation boundaries invalidate shared
  in-flight references so verification is not served from a pre-mutation read.
  Repair status refresh is scoped to the candle page; unavailable or running
  repair status blocks duplicate submissions.
- AD07: consolidate four historical workspace CSS sources into one with the
  same cascade order; remove superseded files. This does not certify removal
  of all redundant rules or DOM mounts.
- AD08: additional OKX contract discovery supports capacity-checked batch
  selection and displays desired activation separately from observed events.
  The existing eight-feed limit and provider-specific validation remain.
  Arbitrary NSE/BSE symbol subscriptions and other crypto adapters are not
  implemented by this increment. Candidate catalog entries are not live feeds.
- AD09: individual dataset removal uses receipt permissions and refreshes the
  lightweight receipt after submission. Prioritize confirmed cleanup under the
  existing supervisor lifecycle guard. Core preset stays additive; do not
  disable formation of non-core intervals until cross-provider derived readers,
  recovery and calendar bars are independently certified. No physical deletion
  or exclusive 1s/5s/1m persistence is claimed.

Regression tests cover revision conflicts, direct execution receipts and
concurrent read coalescing. Exact-head CI and live authenticated verification
remain mandatory. No runtime state or saved host configuration was changed by
these repository edits.


## Independent Intelligence worker lifecycle after #241

Ordinary Quant and Lab jobs, Shadow observations and CaliCells research run
under a separate nonblocking worker flock, dispatched by the existing cron
helper after releasing the runtime lifecycle lock. Cron can return without
waiting for training; duplicate claims are blocked, and execution has a
30-minute bound. Offline quarantine and explicitly confirmed Lab removal
retain lifecycle ownership and also acquire the worker lock without waiting.
The lock order is lifecycle then worker; independent model execution never
acquires lifecycle ownership. A terminal receipt with a matching request ID
is consumed without replay. A matching interrupted RUNNING receipt is
settled UNVERIFIED, not retried automatically. Missing runtime and unknown
completion preserve request identity. The packaged release fixture holds a
model worker open while testing verified runtime stop and a second cron
invocation. Upgrade/rollback must avoid overlap with legacy supervisor
workers; live-host verification is still required.


## Responsive full-width operations console

Remove the legacy implicit half-width card selector and desktop content
caps. All 21 routes retain their current owning panels and access controls.
Overview uses six measured/catalog summary tiles plus market observations
and operational navigation. All Symbols uses independent registry and
configuration columns on wide screens; the existing OKX and India 1m
editors stack on narrower screens. Exchanges/providers retain a full-width
registry without the symbol editor rail. Existing repair, runtime,
storage, indicator, intelligence and security pages inherit the shared
spacing, width and theme; appropriate paired settings share desktop rows.
No dummy market data, made-up storage utilization, invented subscriptions,
new frontend dependencies or extra background telemetry polling. Browser
acceptance checks actual width and overflow at 1920/1440/1024/390 pixels.
The visual mock is a direction, not evidence of provider support or live
capacity. Authenticated host review remains necessary after deployment.
