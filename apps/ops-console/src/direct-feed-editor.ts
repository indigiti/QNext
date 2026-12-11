import type { DirectCatalog, DirectFeedConfig, OpsAPI } from './api';

export function availableDirectSymbols(catalog: DirectCatalog, config: DirectFeedConfig, query: string) {
  const used = new Set(config.feeds.map(feed => feed.instrument_id));
  const q = query.trim().toUpperCase();
  return catalog.instruments.filter(row => !used.has(row.instrument_id) && row.instrument_id.includes(q)).slice(0, 50);
}

export function addDirectSymbol(config: DirectFeedConfig, catalog: DirectCatalog, id: string): DirectFeedConfig {
  const item = catalog.instruments.find(row => row.instrument_id === id);
  if (!item || config.feeds.length >= config.max_feeds || config.feeds.some(row => row.instrument_id === id)) return config;
  return {...config, feeds: [...config.feeds, {adapter: catalog.adapter, instrument_id: id, provider_key: item.provider_key, enabled: false, record_1s: false}]};
}

export function installDirectFeedEditor(host: HTMLElement, api: OpsAPI): void {
  const panel = document.createElement('details');
  panel.className = 'direct-feed-editor';
  panel.innerHTML = `
    <summary>OKX — discover and manage additional symbols</summary>
    <p class="muted">5s / 1m protected. 1s optional. Save settings, then restart from service controls. History is not removed.</p>
    <div class="universal-filters"><label>Find contract <input type="search" placeholder="BTC, ETH…" data-direct="search"></label><label>Discovered contracts <select data-direct="catalog"></select></label><button type="button" data-direct="add">Add</button></div>
    <div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Symbol</th><th>Enabled</th><th>1s</th><th>Remove config</th></tr></thead><tbody data-direct="rows"></tbody></table></div>
    <div class="universal-tabs"><button type="button" data-direct="on">Enable all</button><button type="button" data-direct="off">Disable all</button><button type="button" data-direct="save">Save settings</button><button type="button" data-direct="reload" class="secondary">Reload</button></div>
    <p data-direct="status" role="status" class="muted">Open to load settings.</p>`;
  host.append(panel);
  const get = <T extends HTMLElement>(name: string) => panel.querySelector<T>('[data-direct="' + name + '"]')!;
  let config: DirectFeedConfig | undefined;
  let catalog: DirectCatalog | undefined;
  let busy = false, dirty = false, loaded = false;
  const status = (message: string) => {get('status').textContent = message;};
  const select = get<HTMLSelectElement>('catalog');
  const search = get<HTMLInputElement>('search');
  function render(): void {
    const previous = select.value;
    const results = config && catalog ? availableDirectSymbols(catalog, config, search.value) : [];
    select.replaceChildren(...results.map(row => new Option(row.instrument_id, row.instrument_id)));
    if (results.some(row => row.instrument_id === previous)) select.value = previous;
    select.disabled = busy || !results.length;
    search.disabled = busy || !catalog;
    get<HTMLButtonElement>('add').disabled = busy || !config || !results.length || config.feeds.length >= config.max_feeds;
    for (const name of ['on','off','save','reload']) get<HTMLButtonElement>(name).disabled = busy || (name !== 'reload' && (!config || (name === 'save' ? !dirty : !config.feeds.length)));
    const fragment = document.createDocumentFragment();
    for (const feed of config?.feeds ?? []) {
      const row = document.createElement('tr');
      const name = document.createElement('td'); name.textContent = feed.instrument_id; row.append(name);
      for (const key of ['enabled','record_1s'] as const) {
        const cell = document.createElement('td'), input = document.createElement('input');
        input.type = 'checkbox'; input.checked = feed[key]; input.disabled = busy;
        input.setAttribute('aria-label', feed.instrument_id + ' ' + key);
        input.onchange = () => {feed[key] = input.checked; changed();};
        cell.append(input); row.append(cell);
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
      const [settings, discovery] = await Promise.allSettled([api.directFeeds(), api.directCatalog()]);
      config = settings.status === 'fulfilled' ? settings.value : undefined;
      catalog = discovery.status === 'fulfilled' ? discovery.value : undefined;
      dirty = false; loaded = true;
      status(!config ? 'Configuration unavailable or externally managed.' : !catalog ? 'Discovery unavailable. Existing settings can still be edited.' :
        config.feeds.length + '/' + config.max_feeds + ' configured · ' + catalog.instruments.length + ' compatible contracts · Desired settings, not live state');
    } finally {busy = false; render();}
  }
  panel.addEventListener('toggle', () => {if (panel.open && !loaded) void load();});
  search.oninput = render;
  get('reload').onclick = () => void load();
  get('add').onclick = () => {
    if (!config || !catalog) return;
    const next = addDirectSymbol(config, catalog, select.value);
    if (next !== config) {config = next; changed();}
  };
  for (const name of ['on','off']) get(name).onclick = () => {
    if (!config) return;
    config.feeds.forEach(feed => {feed.enabled = name === 'on';}); changed();
  };
  get('save').onclick = async () => {
    if (!config || busy || !dirty) return;
    busy = true; render(); status('Saving…');
    try {
      config = await api.saveDirectFeeds(config);
      dirty = false;
      status('Saved. Restart required; live activation is not verified.');
    } catch (error) {
      status('Save failed: ' + (error as Error).message);
    } finally {busy = false; render();}
  };
  render();
}
