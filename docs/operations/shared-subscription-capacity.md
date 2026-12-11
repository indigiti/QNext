# U05: shared Upstox research admission

Research subscription proposals now pass the existing pool planner using the
configured connection and keys-per-connection budget, including the default
single socket (1 connection, 1000 keys). Production and research overlapping
keys count once at their effective mode. The planner also checks account mode
limits. Rejected research proposals use the existing research validation
failure path; they do not automatically open a socket or change price formulas.
The shared research telemetry reports the configured budget, not entitlement
or confirmed provider-side subscriptions.

No provider limits or deployment defaults are increased. This check applies
to proposed shared research demand; it does not introduce a new unified
admission controller for all future production-only mutations or other
providers. Live staging capacity and recovery must be measured separately.
