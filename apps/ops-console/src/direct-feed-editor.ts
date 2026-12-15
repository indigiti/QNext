import type { DirectCatalog, DirectFeedConfig, OpsAPI } from './api';

export function availableDirectSymbols(catalog: DirectCatalog, config: DirectFeedConfig, query: string, adapter = '') {
  const used = new Set(config.feeds.map(feed => feed.instrument_id));
  const q = query.trim().toUpperCase();
  return catalog.instruments.filter(row => !used.has(row.instrument_id) && row.instrument_id.includes(q) && (!adapter || (row.adapter ?? catalog.adapter) === adapter)).slice(0, 50);
}

export function addDirectSymbol(config: DirectFeedConfig, catalog: DirectCatalog, id: string): DirectFeedConfig {
  const item = catalog.instruments.find(row => row.instrument_id === id);
  if (!item || config.feeds.length >= config.max_feeds || config.feeds.some(row => row.instrument_id === id)) return config;
  return {...config, feeds: [...config.feeds, {adapter: item.adapter ?? catalog.adapter, instrument_id: id, provider_key: item.provider_key, enabled: false, record_1s: false}]};
}

export function setDirectFeedEnabled(config: DirectFeedConfig, enabled: boolean, adapter = ''): DirectFeedConfig {
  if (!config.feeds.some(feed => (!adapter || feed.adapter === adapter) && feed.enabled !== enabled)) return config;
  return {...config, feeds: config.feeds.map(feed => (!adapter || feed.adapter === adapter) && feed.enabled !== enabled ? {...feed, enabled} : feed)};
}

export function installDirectFeedEditor(host: HTMLElement, api: OpsAPI): void {
  const panel = document.createElement('details');
  panel.className = 'direct-feed-editor';
  panel.innerHTML = `
    <summary>Direct feeds — provider configuration</summary>
    <p class="muted">5s / 1m protected. 1s optional. Historical repair capabilities depend on the adapter. Staging candidates require verification at restart. Save, then restart. History retained.</p>
    <div class="universal-filters"><label>Provider <select data-direct="adapter"><option value="">All providers</option></select></label><label>Find contract <input type="search" placeholder="BTC, ETH…" data-direct="search"></label><label>Contracts / staging candidates <select data-direct="catalog" multiple size="5" aria-label="Select one or more discovered contracts"></select></label><button type="button" data-direct="add">Add selected</button></div>
    <div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Symbol</th><th>Desired enabled</th><th>Recent data</th><th>1s</th><th>Remove config</th></tr></thead><tbody data-direct="rows"></tbody></table></div>
    <div class="universal-tabs"><button type="button" data-direct="on">Enable all</button><button type="button" data-direct="off">Disable all</button><button type="button" data-direct="save">Save settings</button><button type="button" data-direct="reload" class="secondary">Reload</button></div>
    <p data-direct="status" role="status" class="muted">Open to load settings.</p>`;
  host.append(panel);
  const get = <T extends HTMLElement>(name: string) => panel.querySelector<T>('[data-direct="' + name + '"]')!;
  let config: DirectFeedConfig | undefined;
  let catalog: DirectCatalog | undefined;
  let busy = false, dirty = false, loaded = false;
  let recent: Record<string, number> = {};
  const status = (message: string) => {get('status').textContent = message;};
  const select = get<HTMLSelectElement>('catalog');
  const search = get<HTMLInputElement>('search');
  const adapter = get<HTMLSelectElement>('adapter');
  function render(): void {
    const previous = new Set(Array.from(select.selectedOptions, option => option.value));
    const results = config && catalog ? availableDirectSymbols(catalog, config, search.value, adapter.value) : [];
    select.replaceChildren(...results.map(row => new Option(row.instrument_id + (row.candidate ? ' · staging' : '') +
      (row.history_timeframes?.length ? ' · repair ' + row.history_timeframes.join('/') : ''), row.instrument_id)));
    for (const option of Array.from(select.options)) option.selected = previous.has(option.value);
    if (!select.selectedOptions.length && select.options.length) select.options[0].selected = true;
    select.disabled = busy || !results.length;
    search.disabled = busy || !catalog;
    adapter.disabled = busy || (!catalog && !config);
    get<HTMLButtonElement>('add').disabled = busy || !config || !results.length || config.feeds.length >= config.max_feeds;
    const scopedFeeds = (config?.feeds ?? []).filter(feed => !adapter.value || feed.adapter === adapter.value);
    for (const name of ['on','off','save','reload']) get<HTMLButtonElement>(name).disabled = busy || (name !== 'reload' && (!config || (name === 'save' ? !dirty : !scopedFeeds.length)));
    get('on').textContent = adapter.value ? 'Enable selected provider' : 'Enable all';
    get('off').textContent = adapter.value ? 'Disable selected provider' : 'Disable all';
    const fragment = document.createDocumentFragment();
    for (const feed of scopedFeeds) {
      const row = document.createElement('tr');
      const name = document.createElement('td'); name.textContent = feed.instrument_id; row.append(name);
      for (const key of ['enabled','record_1s'] as const) {
        const cell = document.createElement('td'), input = document.createElement('input');
        input.type = 'checkbox'; input.checked = feed[key]; input.disabled = busy;
        input.setAttribute('aria-label', feed.instrument_id + ' ' + key);
        input.onchange = () => {feed[key] = input.checked; changed();};
        cell.append(input); row.append(cell);
        if (key === 'enabled') {
          const observed = document.createElement('td');
          const at = recent[feed.instrument_id];
          observed.textContent = at ? (Date.now() - at <= 30000 ? 'Recent events' : 'Last event ' + new Date(at).toLocaleString()) : 'Not observed';
          row.append(observed);
        }
      }
      const cell = document.createElement('td'), button = document.createElement('button');
      button.type = 'button'; button.textContent = 'Remove'; button.disabled = busy;
      button.setAttribute('aria-label', 'Remove configuration for ' + feed.instrument_id);
      button.onclick = () => {if (config) config.feeds = config.feeds.filter(item => item !== feed); changed();};
      cell.append(button); row.append(cell); fragment.append(row);
    }
    get('rows').replaceChildren(fragment);
  }
  function changed(): void {
    dirty = true; render();
    status((config?.feeds.length ?? 0) + '/' + (config?.max_feeds ?? 0) + ' configured · Unsaved changes');
  }
  async function load(): Promise<void> {
    if (busy || (dirty && !window.confirm('Discard unsaved direct feed changes?'))) return;
    busy = true; render(); status('Loading configuration and exchange metadata…');
    try {
      const [settings, discovery, feed] = await Promise.allSettled([api.directFeeds(), api.directCatalog(), api.feedStatus()]);
      recent = {};
      if (feed.status === 'fulfilled' && feed.value.ok) {
        for (const [id, sample] of Object.entries(feed.value.body?.telemetry?.instruments ?? {})) {
          if (typeof sample.last_received_time_ms === 'number') recent[id] = sample.last_received_time_ms;
        }
      }
      config = settings.status === 'fulfilled' ? settings.value : undefined;
      catalog = discovery.status === 'fulfilled' ? discovery.value : undefined;
      const priorAdapter = adapter.value;
      const adapterNames = new Map<string, string>();
      for (const provider of catalog?.providers ?? []) adapterNames.set(provider.adapter, provider.exchange + ' · ' + provider.state + (provider.history_timeframes?.length ? ' · repair ' + provider.history_timeframes.join('/') : ''));
      for (const feed of config?.feeds ?? []) {
        if (!adapterNames.has(feed.adapter)) adapterNames.set(feed.adapter, feed.adapter + ' · saved');
      }
      for (const row of catalog?.instruments ?? []) {
        const name = row.adapter ?? catalog!.adapter;
        if (!adapterNames.has(name)) adapterNames.set(name, name);
      }
      adapter.replaceChildren(new Option('All providers', ''), ...Array.from(adapterNames, ([value, label]) => new Option(label, value)));
      if (adapterNames.has(priorAdapter)) adapter.value = priorAdapter;
      dirty = false; loaded = true;
      const evidence = catalog?.providers?.map(p => p.exchange + ': ' + p.state + ' (' + p.count + ')').join(' · ') ??
        (catalog ? catalog.instruments.length + ' catalog entries' : 'Provider discovery unavailable');
      status(!config ? 'Configuration unavailable or externally managed.' :
        config.feeds.length + '/' + config.max_feeds + ' configured · ' + evidence);
    } finally {busy = false; render();}
  }
  panel.addEventListener('toggle', () => {if (panel.open && !loaded) void load();});
  search.oninput = render;
  adapter.onchange = render;
  get('reload').onclick = () => void load();
  get('add').onclick = () => {
    if (!config || !catalog) return;
    const ids = Array.from(select.selectedOptions, option => option.value);
    if (!ids.length) { status('Select at least one contract.'); return; }
    if (ids.length > config.max_feeds - config.feeds.length) {
      status('Selection exceeds remaining adapter capacity. Select fewer contracts. No change saved.'); return;
    }
    let next = config;
    for (const id of ids) next = addDirectSymbol(next, catalog, id);
    if (next !== config) {config = next; changed();}
  };
  for (const name of ['on','off']) get(name).onclick = () => {
    if (!config) return;
    const next = setDirectFeedEnabled(config, name === 'on', adapter.value);
    if (next !== config) {config = next; changed();}
  };
  get('save').onclick = async () => {
    if (!config || busy || !dirty) return;
    busy = true; render(); status('Saving…');
    try {
      config = await api.saveDirectFeeds(config);
      dirty = false;
      status('Saved. Restart required; live activation is not verified.');
      panel.dispatchEvent(new Event('qnext-symbol-config-saved',{bubbles:true}));
    } catch (error) {
      status('Save failed: ' + (error as Error).message);
    } finally {busy = false; render();}
  };
  render();
}
