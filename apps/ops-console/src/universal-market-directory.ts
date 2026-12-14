import { OpsAPI, type FeedStatusBody } from './api';
import { installDirectFeedEditor } from './direct-feed-editor';
import { installInstrumentSearch } from './instrument-search';
import { exchangeCandidates, providerCandidates, filterRows, mergeDirectory, marketScopeFor, configuredSymbolRows, directDirectoryEvidence, savedDirectDirectoryEvidence, registeredSymbolRoute, type DirectoryRow } from './universal-catalog';

type Tab = 'exchanges' | 'providers' | 'symbols';
type RegisteredSymbol = { instrument_id: string; ticker?: string; symbol?: string; exchange?: string; asset_class?: string; type?: string; data_mode?: string; synthetic?: boolean };
const api = new OpsAPI({ base: window.__QNEXT_OPS_CONFIG__?.apiBase });
let tab: Tab = 'exchanges';
let rows: Record<Tab, DirectoryRow[]> = {exchanges: [], providers: [], symbols: []};
let page = 0;
let busy = false, refreshPending = false;
let loadedAt = 0;
let settingsAt = 0;
let search = '';
let family = 'All';
let includeCandidates = false;
const PAGE_SIZE = 20;

function text(id: string, value: string): void {
  const element = document.getElementById(id);
  if (element) element.textContent = value;
}

function candidateRows(): void {
  rows.exchanges = exchangeCandidates.map(item => ({name: item.name, family: item.family, detail: 'Adapter / entitlement unverified', state: 'Candidate'}));
  rows.providers = providerCandidates.map(name => ({name, family: 'Data provider', detail: 'Requires capability and entitlement verification', state: 'Candidate'}));
}
candidateRows();

export function installMarketDirectory(grid: HTMLElement): void {
  if (document.getElementById('universal-market-directory')) return;
  const section = document.createElement('section');
  section.id = 'universal-market-directory';
  section.className = 'card universal-directory';
  section.dataset.opsView = 'directory';
  section.hidden = true;
  section.innerHTML = `
    <header class="universal-head"><div><p class="eyebrow">Market data</p><h2 id="directory-title" tabindex="-1">Exchanges</h2><p class="muted">Discovery is not activation.</p></div><button type="button" id="universal-refresh" class="secondary">Refresh</button></header>
    <div class="directory-layout"><div class="directory-registry">
    <div class="universal-tabs" role="group" aria-label="Directory">
      <button type="button" data-directory-route="candles">Recording settings</button>
      <button type="button" id="directory-open-okx">Manage direct feeds</button>
      <button type="button" id="directory-open-india">India 1m watchlist</button>
    </div>
    <label id="directory-candidate-label"><input id="directory-candidates" type="checkbox"> Show candidate catalog</label>
    <div class="universal-filters"><label>Search <input id="universal-search" type="search" autocomplete="off" placeholder="Name, market, state"></label><label>Category <select id="universal-family"><option>All</option></select></label></div>
    <p id="universal-directory-status" role="status" class="muted">Loading registry…</p>
    <div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Name</th><th>Category</th><th>Evidence</th><th>State</th><th>Manage</th></tr></thead><tbody id="universal-directory-rows"></tbody></table></div>
    <footer class="universal-pagination"><span id="universal-directory-count" class="muted"></span><div><button type="button" id="universal-prev" class="secondary">Previous</button> <button type="button" id="universal-next" class="secondary">Next</button></div></footer>
    <p class="universal-note">Registered ≠ live. Candidate entries require a certified adapter.</p>
    </div><aside class="directory-tools" aria-label="Symbol management tools"><h3>Discovery &amp; configuration</h3></aside></div>`;
  grid.prepend(section);
  section.addEventListener('qnext-symbol-config-saved', () => { settingsAt = 0; void refreshMarketDirectory(true); });
  const tools = section.querySelector<HTMLElement>('.directory-tools')!;
  installDirectFeedEditor(tools, api);
  installInstrumentSearch(tools, api);
  section.addEventListener('click', e => {
    if (!(e.target instanceof Element)) return;
    const button = e.target.closest<HTMLButtonElement>('button');
    if (!button) return;
    if (button.id === 'universal-refresh') void refreshMarketDirectory(true);
    else if (button.id === 'universal-prev') {page = Math.max(0,page-1); renderDirectory();}
    else if (button.id === 'universal-next') {page++; renderDirectory();}
    else if (button.id === 'directory-open-okx' || button.dataset.directoryRoute === 'direct-editor') {
      if (tab !== 'symbols') document.querySelector<HTMLButtonElement>('[data-ops-nav="symbols"]')?.click();
      const editor = section.querySelector<HTMLDetailsElement>('.direct-feed-editor');
      if (editor) {editor.open = true; editor.scrollIntoView({block: 'nearest'});}
    } else if (button.id === 'directory-open-india' || button.dataset.directoryRoute === 'minute-editor') {
      const editor = section.querySelector<HTMLDetailsElement>('#indian-instrument-search');
      if (editor) {editor.open = true; editor.scrollIntoView({block: 'nearest'});}
    } else if (button.dataset.directoryRoute === 'market' || button.dataset.directoryRoute === 'settings' || button.dataset.directoryRoute === 'candles') {
      document.querySelector<HTMLButtonElement>('[data-ops-nav="' + (button.dataset.directoryRoute === 'settings' ? 'routing' : button.dataset.directoryRoute) + '"]')?.click();
      const scope = button.dataset.directoryScope;
      const selector = document.querySelector<HTMLSelectElement>('#ops-market-scope');
      if (button.dataset.directoryRoute === 'market' && selector && scope) {
        selector.value = scope;
        selector.dispatchEvent(new Event('change'));
      }
    }
  });
  section.querySelector<HTMLInputElement>('#directory-candidates')?.addEventListener('change', e => {includeCandidates = (e.target as HTMLInputElement).checked; page = 0; family = 'All'; renderDirectory();});
  section.querySelector<HTMLInputElement>('#universal-search')?.addEventListener('input', e => {search = (e.target as HTMLInputElement).value; page = 0; renderDirectory();});
  section.querySelector<HTMLSelectElement>('#universal-family')?.addEventListener('change', e => {family = (e.target as HTMLSelectElement).value; page = 0; renderDirectory();});
  renderDirectory();
}

export function selectDirectoryPage(view: string): void {
  const host = document.getElementById('universal-market-directory');
  if (!host || !['directory','providers','symbols'].includes(view)) return;
  host.dataset.opsView = view;
  host.querySelector<HTMLElement>('.directory-tools')!.hidden = view !== 'symbols';
  const next: Tab = view === 'directory' ? 'exchanges' : view as Tab;
  if (next !== tab) {tab = next; page = 0; family = 'All'; search = ''; host.querySelector<HTMLInputElement>('#universal-search')!.value = '';}
  text('directory-title', {exchanges:'Exchanges',providers:'Data providers',symbols:'All symbols'}[tab]);
  host.querySelector<HTMLElement>('.direct-feed-editor')!.hidden = tab !== 'symbols';
  host.querySelector<HTMLElement>('#indian-instrument-search')!.hidden = tab !== 'symbols';
  host.querySelector<HTMLElement>('#directory-open-okx')!.hidden = tab !== 'symbols';
  host.querySelector<HTMLElement>('#directory-open-india')!.hidden = tab !== 'symbols';
  renderDirectory();
}

function renderDirectory(): void {
  const host = document.getElementById('universal-market-directory');
  if (!host) return;
  const category = host.querySelector<HTMLSelectElement>('#universal-family')!;
  host.querySelector<HTMLElement>('#directory-candidate-label')!.hidden = tab === 'symbols';
  const visible = filterRows(rows[tab], '', 'All', includeCandidates);
  const families = ['All', ...Array.from(new Set(visible.map(row => row.family))).sort()];
  if (!families.includes(family)) family = 'All';
  category.replaceChildren(...families.map(value => new Option(value, value)));
  category.value = family;
  const matched = filterRows(visible, search, family);
  page = Math.min(page, Math.max(0, Math.ceil(matched.length / PAGE_SIZE) - 1));
  const target = host.querySelector<HTMLTableSectionElement>('#universal-directory-rows')!;
  const fragment = document.createDocumentFragment();
  for (const row of matched.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE)) {
    const tr = document.createElement('tr');
    for (const value of [row.name, row.family, row.detail, row.state]) {
      const cell = document.createElement('td'); cell.textContent = value; tr.append(cell);
    }
    const action = document.createElement('td');
    if (row.route) {
      const button = document.createElement('button'); button.type = 'button'; button.className = 'secondary';
      button.dataset.directoryRoute = row.route; if (row.scope) button.dataset.directoryScope = row.scope; button.textContent = 'Manage'; action.append(button);
    } else action.textContent = '—';
    tr.append(action); fragment.append(tr);
  }
  if (!matched.length) {
    const tr = document.createElement('tr'); const td = document.createElement('td');
    td.colSpan = 5; td.textContent = busy ? 'Loading…' : 'No matching entries.'; tr.append(td); fragment.append(tr);
  }
  target.replaceChildren(fragment);
  text('universal-directory-count', matched.length ? 'Showing ' + (page * PAGE_SIZE + 1) + '–' + Math.min((page + 1) * PAGE_SIZE, matched.length) + ' of ' + matched.length : '0 entries');
  host.querySelector<HTMLButtonElement>('#universal-prev')!.disabled = page === 0;
  host.querySelector<HTMLButtonElement>('#universal-next')!.disabled = (page + 1) * PAGE_SIZE >= matched.length;
}

async function registeredSymbols(): Promise<RegisteredSymbol[]> {
  const response = await fetch(new URL('/qnext/api/v1/symbols/', location.origin), {
    credentials: 'same-origin', cache: 'no-store', headers: {Accept: 'application/json'}, signal: AbortSignal.timeout(10000),
  });
  if (!response.ok) throw new Error('Symbol registry HTTP ' + response.status);
  const payload = await response.json() as {symbols?: RegisteredSymbol[]};
  if (!Array.isArray(payload.symbols)) throw new Error('Symbol registry unavailable');
  return payload.symbols.filter(item => typeof item.instrument_id === 'string');
}

function evidenceFromFeed(feed: FeedStatusBody | undefined): void {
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

export async function refreshMarketDirectory(force = false): Promise<void> {
  const includeSettings = tab === 'symbols';
  if (busy) { refreshPending ||= force; return; }
  if (!force && loadedAt && Date.now()-loadedAt<60000 && (!includeSettings || settingsAt && Date.now()-settingsAt<60000)) return;
  if (!document.getElementById('universal-market-directory')) return;
  busy = true;
  text('universal-directory-status', 'Reading registry…');
  try {
    const [feed, symbols, active, gold, swap, direct, minute] = await Promise.allSettled([
      api.feedStatus(), registeredSymbols(), api.activeMarkets(), api.okxGold(), api.okxSwap(),
      api.directFeeds(), includeSettings ? api.minuteWatchlist() : Promise.resolve(undefined),
    ]);
    candidateRows();
    rows.symbols = [];
    if (feed.status === 'fulfilled' && feed.value.ok) evidenceFromFeed(feed.value.body);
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
    if ((gold.status === 'fulfilled' && gold.value.supported) || (swap.status === 'fulfilled' && swap.value.supported)) {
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
    if (includeSettings) {
      rows.symbols = configuredSymbolRows(rows.symbols, direct.status === 'fulfilled' ? direct.value : undefined, minute.status === 'fulfilled' ? minute.value : undefined);
      settingsAt = Date.now();
    } else settingsAt = 0;
    const available = symbols.status === 'fulfilled';
    const feedOK = feed.status === 'fulfilled' && feed.value.ok;
    const configOK = active.status === 'fulfilled';
    loadedAt = Date.now();
    text('universal-directory-status', 'Updated ' + new Date(loadedAt).toLocaleTimeString() + ' · ' +
      (available ? symbols.value.length + ' registered' : 'Registry unavailable') + (includeSettings ? ' · '+rows.symbols.length+' listed'+(direct.status==='rejected'||minute.status==='rejected'?' · Settings incomplete':'') : '') + ' · ' +
      (feedOK ? 'Feed telemetry received' : 'Feed telemetry unavailable') + ' · ' +
      (configOK ? 'Market settings received' : 'Market settings unavailable') + ' · ' +
      (direct.status === 'fulfilled' ? 'Direct settings received' : 'Direct settings unavailable') + '.');
  } finally {
    busy = false; renderDirectory();
    const again = refreshPending; refreshPending = false;
    if (again || (tab === 'symbols' && !includeSettings)) void refreshMarketDirectory(again);
  }
}
