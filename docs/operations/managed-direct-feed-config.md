# U01–U05 supported direct-feed control plane

Authenticated Ops API GET /direct-feed-catalog returns live OKX metadata
compatible with the existing linear swap adapter. Results are bounded and
cached for one minute; discovery never subscribes. Exact discovery and
contract validation still occur before activation at Market Core startup.
Legacy gold routes remain separately managed.

GET /direct-feeds reads the desired additional feed list with a version.
PUT /direct-feeds accepts expected_version and the complete feeds array
(adapter, instrument_id, provider_key, enabled, record_1s). It validates
identity, duplicates, and the existing eight-entry capacity, atomically
writes under a writer lock, and requires an explicit existing service
restart. It does not delete historical data or claim active subscription.
Supervisor QNEXT_DIRECT_FEEDS_CONFIG overrides the admin file and is
read-only to this API. Runtime path identity must match the private admin
configuration path. Missing admin file means no additional feeds.

Only OKX linear swaps supported by the existing adapter are managed here.
This is not arbitrary exchange activation, a universal provider catalog,
or a replacement for the existing NSE historical watchlist controls.
The dashboard editing UI and staging feed verification remain separate.

Bitunix staging pairs BTCUSDT and ETHUSDT are explicit candidates in the shared editor, not discovered or live contracts. They save disabled by default; startup exact public discovery is required before registration. History capability is 1m only, with no fabricated 5s recovery. They share UTC formation and persistence but keep separate engine provenance. Existing OKX canonical-only persistence and derived reads do not extend to this unverified provider. All additional feeds still share the eight-symbol bound. Public-only market data, no order/account integration.
