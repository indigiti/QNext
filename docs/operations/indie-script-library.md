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
