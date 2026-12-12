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
