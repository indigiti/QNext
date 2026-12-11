# U04/U05 direct instrument recording

The existing additional direct-feed configuration accepts an optional
boolean `record_1s` on each feed. Default false preserves deployed behavior.
Example entry: `{"adapter":"okx-linear-swap","instrument_id":"OKX:BTC-USDT-SWAP","provider_key":"BTC-USDT-SWAP","enabled":true,"record_1s":true}`.
Use only an adapter and instrument accepted by existing discovery validation.
All active direct instruments continue to share one pipeline and 5s/1m
formation. 1s ticks, volume updates and clock finalization are limited to
the selected instruments. No additional feed or 1s REST backfill is created.
Duplicate enabled explicit adapter/provider-key pairs are rejected before startup.
The existing maximum additional feed count remains unchanged.

This increment does not add all-exchange catalog discovery, an authenticated
write API, UI controls, legacy OKX gold per-symbol controls, or individual
Indian synthetic profiles. It does not change existing defaults, retention,
provider entitlement or historical recovery.
