import type {OpsAPI, InstrumentSearchResult, InstrumentSearchRow, MinuteWatchlist} from './api';

export function canAddMinuteSymbol(row: InstrumentSearchRow, config: MinuteWatchlist): boolean {
  const ticker = row.trading_symbol.trim().toUpperCase();
  return config.symbols.length < config.max_symbols && /^(NSE|BSE)_(EQ|INDEX)\|.+$/.test(row.instrument_key)
    && /^[A-Z0-9_.&-]{1,32}$/.test(ticker)
    && !config.symbols.some(item => (item.symbol === ticker && item.provider_key.split('_')[0] === row.instrument_key.split('_')[0]) || item.provider_key === row.instrument_key);
}

export function installInstrumentSearch(host: HTMLElement, api: OpsAPI): void {
  const panel = document.createElement('details');
  panel.id = 'indian-instrument-search'; panel.className = 'direct-feed-editor'; panel.hidden = true;
  panel.innerHTML = `<summary>India discovery &amp; 1m watchlist</summary>
    <p class="muted">NSE/BSE: 1m history only (12 symbols combined).</p>
    <div class="universal-filters"><label><input type="checkbox" data-minute="enabled" disabled> Enable 1m polling</label><button type="button" data-minute="reload">Reload settings</button><button type="button" data-minute="save" disabled>Save watchlist</button><button type="button" data-minute="apply">Apply saved settings</button></div>
    <p data-minute="status" role="status">Open to load.</p>
    <div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Selected symbol</th><th>Provider key</th><th>Manage</th></tr></thead><tbody data-minute="rows"></tbody></table></div>
    <form class="universal-filters"><label>Exchange <select><option>NSE</option><option>BSE</option></select></label><label>Symbol or ISIN <input type="search" required minlength="2" maxlength="50"></label><button>Search</button></form>
    <p data-search-status role="status" class="muted">Search instruments.</p>
    <div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Symbol</th><th>Segment</th><th>Provider key</th><th>Manage</th></tr></thead><tbody data-search-rows></tbody></table></div>
    <div class="universal-tabs"><button type="button" data-prev disabled>Previous</button><button type="button" data-next disabled>Next</button></div>`;
  host.append(panel);
  const get = <T extends HTMLElement>(name: string) => panel.querySelector<T>('[data-minute="' + name + '"]')!;
  const form = panel.querySelector('form')!, exchange = form.querySelector('select')!, query = form.querySelector('input')!, submit = form.querySelector('button')!;
  const searchStatus = panel.querySelector<HTMLElement>('[data-search-status]')!, body = panel.querySelector<HTMLElement>('[data-search-rows]')!;
  const prev = panel.querySelector<HTMLButtonElement>('[data-prev]')!, next = panel.querySelector<HTMLButtonElement>('[data-next]')!;
  const enabled = get<HTMLInputElement>('enabled');
  let config: MinuteWatchlist | undefined, dirty = false, busy = false;
  let request: {exchange: string; query: string} | undefined, page: InstrumentSearchResult['page'] | undefined, results: InstrumentSearchRow[] = [];
  const status = (message: string) => { get('status').textContent = message; };
  function render(): void {
    enabled.disabled = busy || !config;
    get<HTMLButtonElement>('save').disabled = busy || !config || !dirty;
    get<HTMLButtonElement>('reload').disabled = busy;
    get('rows').replaceChildren();
    for (const item of config?.symbols ?? []) {
      const row = document.createElement('tr');
      for (const value of [item.provider_key.split('_')[0] + ':' + item.symbol, item.provider_key]) { const td = document.createElement('td'); td.textContent = value; row.append(td); }
      const td = document.createElement('td'), button = document.createElement('button');
      button.type = 'button'; button.textContent = 'Remove'; button.disabled = busy;
      button.onclick = () => { if (!config || busy) return; config.symbols = config.symbols.filter(s => s !== item); changed(); };
      const toggle = document.createElement('button');
      toggle.type = 'button'; toggle.textContent = item.disabled ? 'Enable' : 'Disable'; toggle.disabled = busy;
      toggle.onclick = () => { item.disabled = !item.disabled || undefined; changed(); };
      td.append(toggle, button); row.append(td); get('rows').append(row);
    }
    body.replaceChildren();
    for (const item of results) {
      const row = document.createElement('tr');
      for (const value of [item.trading_symbol, item.segment, item.instrument_key]) { const td = document.createElement('td'); td.textContent = value; row.append(td); }
      const td = document.createElement('td'), button = document.createElement('button');
      button.type = 'button'; button.textContent = 'Add to 1m'; button.disabled = busy || !config || !canAddMinuteSymbol(item, config);
      button.onclick = () => {
        if (!config || busy || !canAddMinuteSymbol(item, config)) return;
        config.symbols.push({symbol: item.trading_symbol.trim().toUpperCase(), name: item.name || item.trading_symbol, provider_key: item.instrument_key});
        changed();
      };
      td.append(button); row.append(td); body.append(row);
    }
  }
  function changed(): void { dirty = true; render(); status((config?.symbols.length ?? 0) + '/12 selected · Unsaved changes'); }
  async function loadSettings(): Promise<void> {
    if (busy || (dirty && !window.confirm('Discard changes?'))) return;
    busy = true; render();
    try {
      const [settings, feed] = await Promise.allSettled([api.minuteWatchlist(), api.feedStatus()]);
      if (settings.status !== 'fulfilled') throw settings.reason;
      config = settings.value; dirty = false;
      const running = feed.status === 'fulfilled' && feed.value.ok ? feed.value.body?.nse_1m?.enabled : undefined;
      enabled.checked = config.enabled ?? running ?? false;
      status(config.symbols.length + '/' + config.max_symbols + ' configured · Saved: ' + (config.enabled === null ? 'host legacy setting' : config.enabled ? 'ON' : 'OFF') + ' · Runtime: ' + (running === undefined ? 'unverified' : running ? 'ON' : 'OFF') + '. Host OFF overrides ON.');
    } catch (error) { config = undefined; dirty = false; status('Settings unavailable: ' + (error as Error).message); }
    finally { busy = false; render(); }
  }
  enabled.onchange = changed;
  get('reload').onclick = () => void loadSettings();
  get('apply').onclick = () => document.querySelector<HTMLButtonElement>('[data-ops-nav="runtime"]')?.click();
  get('save').onclick = async () => {
    if (!config || busy || !dirty) return;
    busy = true; render();
    try { config = await api.saveMinuteWatchlist(config, enabled.checked); dirty = false; status('Watchlist saved. Apply via System Health.'); panel.dispatchEvent(new Event('qnext-symbol-config-saved',{bubbles:true})); }
    catch (error) { status('Save unconfirmed: ' + (error as Error).message + '. Reload first.'); }
    finally { busy = false; render(); }
  };
  panel.addEventListener('toggle', () => { if (panel.open && !config && !busy) void loadSettings(); });
  async function load(n: number): Promise<void> {
    if (!request || submit.disabled) return;
    submit.disabled = prev.disabled = next.disabled = true; results = []; page = undefined; render(); searchStatus.textContent = 'Searching Upstox…';
    try { const result = await api.instrumentSearch(request.exchange, request.query, n); page = result.page; results = result.instruments; render(); searchStatus.textContent = page.total_records + ' matches · page ' + page.page_number + '/' + Math.max(1, page.total_pages); }
    catch (error) { searchStatus.textContent = (error as Error).message; }
    finally { submit.disabled = false; prev.disabled = !page || page.page_number <= 1; next.disabled = !page || page.page_number >= page.total_pages || page.page_number >= 10000; }
  }
  form.onsubmit = event => { event.preventDefault(); if (submit.disabled) return; request = {exchange: exchange.value, query: query.value.trim()}; void load(1); };
  prev.onclick = () => { if (page) void load(page.page_number - 1); };
  next.onclick = () => { if (page) void load(page.page_number + 1); };
  render();
}
