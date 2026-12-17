import type {DirectFeedConfig, MinuteWatchlist} from './api';
// Candidate metadata is not a claim of API availability, entitlement or adapter support.
// Only authenticated configuration and observed runtime data establish readiness.
export const exchangeCandidates = [
  ...'NSE|BSE|MCX|NSE IX|BSE IX|NYSE|NASDAQ|CME|LSE|HKEX|SGX|JPX|Euronext|ASX|Xetra|TSX|Forex / OTC'.split('|').map(name => ({name, family: 'Traditional'})),
  ...'Alpaca|Backpack|Bequant|BigONE|Binance|Binance COIN-M|Binance US|Binance USD-M|BingX|BIT.TEAM|Bit2C|Bit2Me|bitbank|Bitbns|Bitfinex|bitFlyer|Bitget|Bithumb|BitoPro|Bitrue|Bitso|Bitstamp|BitTrade|Bitvavo|Blockchain.com|BloFin|BTC Markets|BtcBox|BTCTurk|BTSE|Bullish|Bybit|Bybit EU|Bybit Indonesia|CEX.IO|Coinbase Advanced|Coinbase Exchange|Coinbase International|Coincheck|CoinMate|CoinOne|Coins.ph|CoinSpot|Crypto.com|Cryptomus|DeepCoin|Delta Exchange|Deribit|DigiFinex|FMFW.io|Foxbit|Gate|Gate EU|Gemini|HashKey Global|HitBTC|HollaEx|HTX|Independent Reserve|INDODAX|Interactive Brokers|Kraken|Kraken Futures|KuCoin|KuCoin Futures|Latoken|LBank|Luno|Mercado Bitcoin|MEXC Global|Mudrex|MyOKX (EEA)|NDAX|OKX|OKX (US)|One Trading|p2b|Paymium|Phemex|Poloniex|Revolut X|Tokocrypto|Toobit|Upbit|Weex|WhiteBit|WOO X|XT|Zaif|Zebpay|Bitunix'.split('|').map(name => ({name, family: 'Crypto API'})),
  ...'Apex|Aster|Derive|dYdX|Extended|GRVT|Hibachi|Hyperliquid|Lighter|Mode Trade|Nado|Pacifica|Paradex|Polymarket|WOOFI PRO'.split('|').map(name => ({name, family: 'Decentralized API'})),
] as const;

export const providerCandidates = [
  'Upstox', 'Dhan', 'Zerodha Kite', 'FYERS', 'Angel One', 'Groww', 'ICICI Direct',
  'Shoonya', 'TrueData', 'Global Datafeeds', 'OKX', 'Bitunix', 'Binance', 'Bybit',
  'Coinbase', 'Kraken', 'CCXT Discovery', 'Databento', 'Interactive Brokers',
  'Alpaca', 'Massive', 'Twelve Data', 'OANDA',
];

export type MarketScope = 'india' | 'other' | 'nse-minute';
export type DirectoryRow = { name: string; family: string; detail: string; state: 'Observed' | 'Configured' | 'Candidate' | 'Registered'; route?: 'market' | 'settings' | 'candles' | 'direct-editor' | 'minute-editor'; scope?: MarketScope };
export function filterRows(rows: readonly DirectoryRow[], search: string, family: string, includeCandidates = true): DirectoryRow[] {
  const q = search.trim().toLowerCase();
  return rows.filter(row => (includeCandidates || row.state !== 'Candidate') && (family === 'All' || family === row.family) &&
    (!q || row.name.toLowerCase().includes(q) || row.family.toLowerCase().includes(q) ||
      row.detail.toLowerCase().includes(q) || row.state.toLowerCase().includes(q)));
}

export function mergeDirectory(candidates: readonly DirectoryRow[], evidence: readonly DirectoryRow[]): DirectoryRow[] {
  const rows = new Map(candidates.map(row => [row.name.toLowerCase(), row]));
  for (const row of evidence) {
    const key = row.name.toLowerCase();
    const prior = rows.get(key);
    // Observed quotes do not replace saved configuration evidence or its
    // management route. Preserve both without asserting live certification.
    if (prior && (prior.state === 'Configured' || row.state === 'Configured') &&
        (prior.state === 'Observed' || prior.state === 'Configured') &&
        (row.state === 'Observed' || row.state === 'Configured')) {
      const configured = prior.state === 'Configured' ? prior : row;
      const other = configured === prior ? row : prior;
      const detail = [...new Set([...configured.detail.split(' · '), ...other.detail.split(' · ')])].join(' · ');
      rows.set(key, {...configured, detail, route: configured.route ?? other.route, scope: configured.scope ?? other.scope});
    } else if (!prior || row.state !== 'Candidate' || prior.state === 'Candidate') {
      rows.set(key, row);
    }
  }
  return Array.from(rows.values()).sort((a,b) =>
    Number(a.state === 'Candidate') - Number(b.state === 'Candidate') || a.name.localeCompare(b.name));
}

// Route historical-only symbols to the existing minute watchlist and keep
// independently managed direct feeds separate from Indian core subscriptions.
export function marketScopeFor(exchange: string, mode?: string): MarketScope {
  if (mode === 'historical_1m' || mode === 'history_1m') return 'nse-minute';
  return ['NSE','BSE','QNEXT'].includes(exchange.toUpperCase()) ? 'india' : 'other';
}

// Desired configuration never implies an active subscription or fresh bars.
export function registeredSymbolRoute(id: string, exchange: string, mode: string | undefined, directIDs: ReadonlySet<string>): Pick<DirectoryRow, 'route' | 'scope'> {
  if (directIDs.has(id)) return {route: 'direct-editor', scope: 'other'};
  const scope = marketScopeFor(exchange, mode);
  return {route: scope === 'nse-minute' ? 'minute-editor' : 'market', scope};
}

export function configuredSymbolRows(rows: DirectoryRow[], direct?: DirectFeedConfig, minute?: MinuteWatchlist): DirectoryRow[] {
  const byID = new Map(rows.map(row => [row.name,row]));
  function add(name: string, detail: string, route: 'direct-editor' | 'minute-editor', scope: MarketScope) {
    const prior = byID.get(name);
    byID.set(name,{name,family:name.split(':')[0]!,detail: (prior ? prior.detail+' · ' : '')+detail,
      state: prior ? 'Registered' : 'Configured',route,scope});
  }
  for (const item of direct?.feeds ?? []) add(item.instrument_id,
    'Saved '+(item.enabled?'ON':'OFF')+' · 1s '+(item.record_1s?'ON':'OFF'),'direct-editor','other');
  for (const item of minute?.symbols ?? []) add(item.provider_key.split('_')[0]+':'+item.symbol,
    '1m · Saved '+(item.disabled?'OFF':minute!.enabled===null?'host setting':minute!.enabled?'ON':'OFF'),'minute-editor','nse-minute');
  return [...byID.values()].sort((a,b)=>a.name.localeCompare(b.name));
}

export function directDirectoryEvidence(feeds: NonNullable<NonNullable<import('./api').FeedStatusBody['direct_feeds']>['feeds']>): { exchanges: DirectoryRow[]; providers: DirectoryRow[] } {
  type Group = { active: number; enabled: number; total: number };
  const exchangeGroups = new Map<string, Group>();
  const providerGroups = new Map<string, Group>();
  const record = (groups: Map<string, Group>, name: string, enabled: boolean, active: boolean) => {
    if (!name) return;
    const group = groups.get(name) ?? { active: 0, enabled: 0, total: 0 };
    group.total++;
    if (enabled) group.enabled++;
    if (active) group.active++;
    groups.set(name, group);
  };
  for (const item of feeds) {
    const exchange = item.exchange || item.spec.instrument_id.split(':')[0] || '';
    const adapter = item.spec.adapter;
    // Configured adapter names are not exchange identities. Use runtime binding
    // authority when present and explicit known adapter families when pending.
    const provider = item.provider || (/^okx(?:-|$)/i.test(adapter) ? 'OKX' :
      /^bitunix(?:-|$)/i.test(adapter) ? 'Bitunix' : adapter);
    record(exchangeGroups, exchange.toUpperCase(), item.spec.enabled, item.active);
    record(providerGroups, provider.toUpperCase(), item.spec.enabled, item.active);
  }
  const rows = (groups: Map<string, Group>, provider: boolean): DirectoryRow[] =>
    Array.from(groups, ([name, group]) => ({
      name, family: provider ? 'Data provider' : (exchangeCandidates.find(candidate => candidate.name.toUpperCase() === name)?.family ?? 'Other API'), state: 'Configured',
      route: 'direct-editor', scope: 'other',
      detail: group.active + '/' + group.enabled + ' prepared · ' + group.total + ' configured; live health separate',
    }));
  return { exchanges: rows(exchangeGroups, false), providers: rows(providerGroups, true) };
}


// Desired configuration can outlive the runtime registry (including disabled
// adapters). List it without inventing active subscriptions or quote evidence.
export function savedDirectDirectoryEvidence(config?: DirectFeedConfig): {exchanges:DirectoryRow[];providers:DirectoryRow[]} {
  const groups = directDirectoryEvidence((config?.feeds ?? []).map(spec => ({spec,active:false})));
  const saved = (row: DirectoryRow): DirectoryRow => ({
    ...row, detail: row.detail.replace(/^0\/([0-9]+) prepared · /, '$1 enabled in saved settings · ')
      .replace('; live health separate','; runtime not asserted'),
  });
  return {exchanges:groups.exchanges.map(saved),providers:groups.providers.map(saved)};
}
