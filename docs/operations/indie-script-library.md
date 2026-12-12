# Indie v5 source library

Admin > Indicators & Pine > Add Indie Script reuses the existing authenticated
custom indicator catalog. Source can be pasted, imported, edited, exported or
deleted; the source envelope requires the v5 header and at most 256 KiB.
This is not a compiler check. Source is stored in the existing private config
catalog, with the same attribution and license metadata as Pine scripts.
No new market data files, process, package or runtime are introduced.

Indie is source-only: enabled=true is refused on the server, and the public
chart manifest excludes Indie even if an incorrect enabled flag is present.
Never run Indie as ordinary Python or pass it through PineTS. Existing Pine
and native indicators continue to use the existing Vela engines.

Official documentation: https://charting.com/docs/indie/Overview
Official compiler/conversion MCP guidance:
https://charting.com/docs/guide/platform/ai-assistant/Mcp-server-guide

For now, export source and validate in the official IDE or an authenticated MCP
client. No automatic transfer of proprietary source or QNeXT candles occurs.
Conversion requires an independent source artifact and numerical/visual parity
tests before promotion as an executable Pine indicator. No automatic conversion
or embedded compiler is provided in this release.

Native execution requires a verified supported runtime/licensing contract,
resource isolation, shared canonical candle input, deterministic live/history
parity including multi-timeframe semantics, and Vela output integration. It
must not introduce another persistent market-data store.

## Isolated QNeXT test chart

Admin > Indicators > Open test chart mounts the existing Vela workspace in a separate historical-only mode. It starts only on request and is removed on close or navigation away. Select the matching QNeXT instrument and interval and add an explicitly saved, enabled Pine/native companion to compare behavior. Production workspace persistence is separate; no Shadow-Live observations or tab quote subscriptions are installed. This is a companion preview, not Indie execution or certified conversion. The official Indie IDE link opens charting.com separately; no source or QNeXT feed is automatically transferred.

Charting.com documents a remote indicator API (https://charting.com/platform-api) and external CSV/feed descriptors (https://charting.com/docs/indie/External-data/External-data-overview). These are potential integration paths, not evidence of an embeddable runtime, custom OHLC authority or guaranteed second-bar alignment. Before enabling any remote bridge obtain provider redistribution permission, verify authentication/data contract, isolate credentials server-side, and certify parity with exact canonical candle inputs. Do not send private scripts or licensed data without authorization.
