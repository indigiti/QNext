import type { OpsAPI, FeedStatusBody } from './api';
import { exchangeCandidates, providerCandidates, mergeDirectory, marketScopeFor, configuredSymbolRows, directDirectoryEvidence, savedDirectDirectoryEvidence, registeredSymbolRoute, type DirectoryRow } from './universal-catalog';

export type Tab = 'exchanges' | 'providers' | 'symbols';
export type RegisteredSymbol = { instrument_id: string; ticker?: string; symbol?: string; exchange?: string; asset_class?: string; type?: string; data_mode?: string; synthetic?: boolean };

export function candidateRows(rows: Record<Tab, DirectoryRow[]>): void {
  rows.exchanges = exchangeCandidates.map(item => ({name: item.name, family: item.family, detail: 'Adapter / entitlement unverified', state: 'Candidate'}));
  rows.providers = providerCandidates.map(name => ({name, family: 'Data provider', detail: 'Requires capability and entitlement verification', state: 'Candidate'}));
}

function evidenceFromFeed(rows: Record<Tab, DirectoryRow[]>, feed: FeedStatusBody | undefined): void {
  if (!feed) return;
  const exchangeEvidence: DirectoryRow[] = [];
  for (const market of feed.markets ?? []) {
    if (!market.exchange) continue;
    exchangeEvidence.push({name: market.exchange, family: 'Traditional', detail: 'Active core market reported by Market Core', state: 'Configured', route: 'market', scope: marketScopeFor(market.exchange)});
  }
  const direct = directDirectoryEvidence(feed.direct_feeds?.feeds ?? []);
  rows.exchanges = mergeDirectory(rows.exchanges, [...exchangeEvidence, ...direct.exchanges]);
  const providerEvidence: DirectoryRow[] = Object.keys(feed.telemetry?.providers ?? {}).map(name => ({
    name, family: 'Data provider', detail: 'Telemetry observed; health unverified', state: 'Observed', route: 'settings',
  }));
  rows.providers = mergeDirectory(rows.providers, [...direct.providers, ...providerEvidence]);
}


export async function loadDirectorySnapshot(api: Pick<OpsAPI,'feedStatus'|'activeMarkets'|'directFeeds'|'minuteWatchlist'|'okxGold'|'okxSwap'>,
  registeredSymbols: () => Promise<RegisteredSymbol[]>, includeSettings: boolean) {
    const [feed, symbols, active, direct, minute] = await Promise.allSettled([
      api.feedStatus(), registeredSymbols(), api.activeMarkets(),
      api.directFeeds(), includeSettings ? api.minuteWatchlist() : Promise.resolve(undefined),
    ]);
    // Current Market Core exposes both reserved OKX controls in the shared
    // direct-feed state. Only older/unavailable cores need the legacy probes.
    const specs = feed.status === 'fulfilled' && feed.value.ok ? feed.value.body?.direct_feeds?.feeds ?? [] : [];
    const hasGold = specs.some(item => item.spec.adapter === 'okx-xperp');
    const hasSwap = specs.some(item => item.spec.instrument_id === 'OKX:XAU-USDT-SWAP');
    const [gold, swap] = await Promise.allSettled([
      hasGold ? Promise.resolve(undefined) : api.okxGold(),
      hasSwap ? Promise.resolve(undefined) : api.okxSwap(),
    ]);
    const rows: Record<Tab, DirectoryRow[]> = {exchanges: [], providers: [], symbols: []};
    candidateRows(rows);
    rows.symbols = [];
    if (feed.status === 'fulfilled' && feed.value.ok) evidenceFromFeed(rows, feed.value.body);
    if (active.status === 'fulfilled') {
      for (const name of active.value.available) {
        const exchange = ['SENSEX','BANKEX'].includes(name) ? 'BSE' : 'NSE';
        const previous = rows.exchanges.find(row => row.name === exchange);
        if (previous?.state !== 'Configured') rows.exchanges = mergeDirectory(rows.exchanges, [{
          name: exchange, family: 'Traditional', state: 'Configured',
          detail: 'Core market controls available', route: 'market', scope: 'india',
        }]);
      }
    }
    if ((gold.status === 'fulfilled' && gold.value?.supported) || (swap.status === 'fulfilled' && swap.value?.supported)) {
      rows.exchanges = mergeDirectory(rows.exchanges, [{name: 'OKX', family: 'Crypto API', detail: 'Direct feed controls available', state: 'Configured', route: 'market', scope: 'other'}]);
      rows.providers = mergeDirectory(rows.providers, [{name: 'OKX', family: 'Data provider', detail: 'Direct feed controls available', state: 'Configured', route: 'market', scope: 'other'}]);
    }
    if (direct.status === 'fulfilled') {
      const saved = savedDirectDirectoryEvidence(direct.value);
      rows.exchanges = mergeDirectory(rows.exchanges, saved.exchanges);
      rows.providers = mergeDirectory(rows.providers, saved.providers);
    }
    const directIDs = new Set([
      ...(feed.status === 'fulfilled' && feed.value.ok ? feed.value.body?.direct_feeds?.feeds ?? [] : []).map(item => item.spec.instrument_id),
      ...(direct.status === 'fulfilled' ? direct.value?.feeds ?? [] : []).map(item => item.instrument_id),
    ]);
    if (symbols.status === 'fulfilled') rows.symbols = symbols.value.map(symbol => ({
      name: symbol.instrument_id, family: symbol.exchange || symbol.instrument_id.split(':')[0] || 'Unknown',
      detail: [symbol.ticker ?? symbol.symbol, symbol.data_mode, symbol.asset_class ?? symbol.type].filter(Boolean).join(' · ') || 'Market Core registry',
      state: 'Registered',
      ...registeredSymbolRoute(symbol.instrument_id, symbol.exchange || symbol.instrument_id.split(':')[0], symbol.data_mode, directIDs),
    }));
    // Runtime preparation and REST repair are separate from saved settings
    // and from actual candle coverage. Older cores must remain unknown.
    const prepared = new Map(specs.map(item => [item.spec.instrument_id, item]));
    for (const row of rows.symbols) {
      const item = prepared.get(row.name);
      if (!item) continue;
      row.detail += item.active
        ? ' · Prepared recording ' + (item.canonical_recording_timeframes?.join('/') || 'unknown') +
          ' · REST repair ' + (item.history_timeframes?.join('/') || 'unknown')
        : ' · Not prepared';
    }
    if (includeSettings) {
      rows.symbols = configuredSymbolRows(rows.symbols, direct.status === 'fulfilled' ? direct.value : undefined, minute.status === 'fulfilled' ? minute.value : undefined);
    }
    const available = symbols.status === 'fulfilled';
    const feedOK = feed.status === 'fulfilled' && feed.value.ok;
    const configOK = active.status === 'fulfilled';
    const loadedAt = Date.now();
    const status = 'Updated ' + new Date(loadedAt).toLocaleTimeString() + ' · ' +
      (available ? symbols.value.length + ' registered' : 'Registry unavailable') + (includeSettings ? ' · '+rows.symbols.length+' listed'+(direct.status==='rejected'||minute.status==='rejected'?' · Settings incomplete':'') : '') + ' · ' +
      (feedOK ? 'Feed telemetry received' : 'Feed telemetry unavailable') + ' · ' +
      (configOK ? 'Market settings received' : 'Market settings unavailable') + ' · ' +
      (direct.status === 'fulfilled' ? 'Direct settings received' : 'Direct settings unavailable') + '.';
    return {rows, loadedAt, settingsAt: includeSettings ? loadedAt : 0, status};
}
