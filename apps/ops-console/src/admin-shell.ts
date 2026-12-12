import './admin-shell.css';
import './admin-sylva.css';
import './admin-sylva-v2.css';
import './admin-sylva-v3.css';
import './admin-all-screens.css';
import { installMarketDirectory, refreshMarketDirectory, selectDirectoryPage } from './universal-market-directory';
import './universal-console.css';
import { installScreenPages, syncScreenPageSections } from './admin-screens';
import { startSystemFlow, systemFlowMarkup, selectFlowPage } from './system-flow-dashboard';

import { installEvidencePages, refreshEvidencePage } from './operations-evidence';

export {};

type View =
  | 'dashboard'
  | 'market'
  | 'directory' | 'providers' | 'symbols' | 'routing' | 'sessions' | 'pipeline' | 'jobs' | 'audit'
  | 'candles'
  | 'synthetic'
  | 'indicators'
  | 'intelligence'
  | 'lab'
  | 'runtime'
  | 'releases'
  | 'diagnostics'
  | 'storage'
  | 'settings'
  | 'security';

type ViewMeta = {
  title: string;
  description: string;
};

const views: Record<View, ViewMeta> = {
  dashboard: {
    title: 'Overview',
    description: 'Trace live market data through the system, inspect failing layers, and verify persisted candles.',
  },
  directory: {
    title: 'Exchanges',
    description: 'Exchange and provider catalog, registered instruments and available configuration routes.',
  },
  providers: { title: 'Data providers', description: 'Configured and observed providers.' },
  symbols: { title: 'All symbols', description: 'Registered instruments and direct-feed settings.' },
  routing: { title: 'Provider routing', description: 'Market configuration and broker credentials.' },
  sessions: { title: 'Market sessions', description: 'Exchange calendars and future session rules.' },
  pipeline: { title: 'Data pipeline', description: 'Live feed, candle integrity and acceptance evidence.' },
  jobs: { title: 'Scheduled jobs', description: 'Observed maintenance and supervisor activity.' },
  audit: { title: 'Audit log', description: 'Recent authenticated administration API responses.' },
  market: {
    title: 'Markets',
    description: 'Live feed, browser transport, active markets and current-day canonical 5s health.',
  },
  candles: {
    title: 'Repair & History',
    description: 'Candle formation, chart-visible intervals and historical recovery controls.',
  },
  synthetic: {
    title: 'Synthetic',
    description: 'NIFTY-SYN+ research synthetic and isolated forward paper evaluation.',
  },
  indicators: {
    title: 'Indicators',
    description: 'Custom indicator catalog, Pine v6 scripts and chart feature contracts.',
  },
  intelligence: {
    title: 'Quant Intelligence',
    description: 'Production candidates, controlled training, promotion gates and rollback.',
  },
  lab: {
    title: 'Intelligence Lab',
    description: 'Isolated chart experiments, ML challengers, backtests and certification.',
  },
  runtime: {
    title: 'System health',
    description: 'Market Core state and service lifecycle controls.',
  },
  releases: {
    title: 'Releases',
    description: 'Activate a release or roll back to the previous deployment.',
  },
  storage: {
    title: 'Storage & Cleanup',
    description: 'Manage retention, recycle expired history and verify actual reclaimed bytes.',
  },
  diagnostics: {
    title: 'Diagnostics',
    description: 'Runtime diagnostics and recent Market Core logs.',
  },
  settings: {
    title: 'Settings',
    description: 'Workspace defaults and preferences.',
  },
  security: {
    title: 'Security',
    description: 'Admin access recovery and security controls.',
  },
};

// One visible navigation list; keep stable routes and route-scoped polling.
const navGroups: Array<{ label: string; items: Array<{ view: View; label: string; icon: string }> }> = [
  { label: 'Command Centre', items: [
    { view: 'dashboard', label: 'Overview', icon: '▦' },
  ] },
  { label: 'Markets', items: [
    { view: 'market', label: 'Market health & subscriptions', icon: '◉' },
    { view: 'directory', label: 'Exchanges', icon: '◎' },
    { view: 'providers', label: 'Data providers', icon: '◎' },
    { view: 'symbols', label: 'All symbols', icon: '◉' },
    { view: 'routing', label: 'Provider routing', icon: '◎' },
    { view: 'sessions', label: 'Market sessions', icon: '▦' },
  ] },
  { label: 'Data & Storage', items: [
    { view: 'storage', label: 'Storage & Cleanup', icon: '▤' },
    { view: 'candles', label: 'Repair & History', icon: '▥' },
    { view: 'pipeline', label: 'Data pipeline', icon: '◉' },
  ] },
  { label: 'Synthetic Engine', items: [
    { view: 'synthetic', label: 'Synthetic Health', icon: '◇' },
  ] },
  { label: 'Indicators', items: [
    { view: 'indicators', label: 'Indicators & Pine', icon: '⌁' },
  ] },
  { label: 'Intelligence', items: [
    { view: 'intelligence', label: 'Quant Intelligence', icon: '◫' },
    { view: 'lab', label: 'Intelligence Lab', icon: '◈' },
  ] },
  { label: 'System Operations', items: [
    { view: 'runtime', label: 'System health', icon: '⚡' },
    { view: 'jobs', label: 'Scheduled jobs', icon: '⚡' },
    { view: 'audit', label: 'Audit log', icon: '▤' },
    { view: 'diagnostics', label: 'Logs & diagnostics', icon: '▤' },
    { view: 'releases', label: 'Releases & rollback', icon: '⬆' },
  ] },
  { label: 'Settings', items: [
    { view: 'settings', label: 'Settings', icon: '⚙' },
    { view: 'security', label: 'Security', icon: '◆' },
  ] },
];

function html(value: unknown): string {
  return String(value ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#039;');
}

function findCard(selector: string): HTMLElement | null {
  return document.querySelector(selector)?.closest<HTMLElement>('.card') ?? null;
}

function setCardView(card: HTMLElement | null, view: View, stableID?: string): void {
  if (!card) return;
  if (stableID && !card.id) card.id = stableID;
  card.dataset.opsView = view;
}

function classifyCards(): void {
  setCardView(findCard('#runtime-status'), 'runtime', 'runtime-card');
  setCardView(findCard('#release-status'), 'releases', 'release-card');
  setCardView(document.querySelector<HTMLElement>('#diagnostics-card'), 'diagnostics');
  setCardView(document.querySelector<HTMLElement>('#storage-health-card'), 'storage');

  setCardView(document.querySelector<HTMLElement>('#feed-status-card'), 'market');
  setCardView(document.querySelector<HTMLElement>('#active-markets-card'), 'market');
  setCardView(document.querySelector<HTMLElement>('#okx-gold-card'), 'market');
  setCardView(document.querySelector<HTMLElement>('#okx-swap-card'), 'market');
  setCardView(document.querySelector<HTMLElement>('#symbol-universes-card'), 'market');

  setCardView(document.querySelector<HTMLElement>('#candle-timeframes-card'), 'candles');
  setCardView(document.querySelector<HTMLElement>('#chart-timeframes-card'), 'candles');
  setCardView(document.querySelector<HTMLElement>('#historical-repair-card'), 'candles');

  setCardView(document.querySelector<HTMLElement>('#syn-plus-status-card'), 'synthetic');
  setCardView(document.querySelector<HTMLElement>('#custom-indicators-card'), 'indicators');
  setCardView(document.querySelector<HTMLElement>('#quant-intelligence-card'), 'intelligence');
  setCardView(document.querySelector<HTMLElement>('#intelligence-lab-card'), 'lab');

  setCardView(document.querySelector<HTMLElement>('#workspace-settings-card'), 'settings');
  setCardView(findCard('#secret-form'), 'routing', 'broker-secrets-card');
  setCardView(findCard('#config-editor'), 'routing', 'market-config-card');
  setCardView(document.querySelector<HTMLElement>('#session-policy-card'), 'sessions');
  setCardView(document.querySelector<HTMLElement>('#admin-access-card'), 'security');

  document.querySelectorAll<HTMLElement>('main.grid > .card:not([data-ops-view])').forEach((card) => {
    const id = card.id.toLowerCase();
    const text = `${id} ${card.querySelector('.eyebrow')?.textContent ?? ''} ${card.querySelector('h2')?.textContent ?? ''}`.toLowerCase();
    if (text.includes('intelligence lab')) {
      card.dataset.opsView = 'lab';
    } else if (text.includes('quant intelligence') || text.includes('model') || text.includes('strategy')) {
      card.dataset.opsView = 'intelligence';
    } else if (text.includes('indicator')) {
      card.dataset.opsView = 'indicators';
    } else if (text.includes('synthetic') || text.includes('syn+')) {
      card.dataset.opsView = 'synthetic';
    } else if (text.includes('diagnostic')) {
      card.dataset.opsView = 'diagnostics';
    } else if (text.includes('security') || text.includes('recovery') || text.includes('admin access')) {
      card.dataset.opsView = 'security';
    } else {
      card.dataset.opsView = 'settings';
    }
  });
}

// Inline, fixed SVG glyphs keep the navigation crisp across DPI and
// platforms without loading a font CDN or additional icon runtime.
const navIconPaths: Record<View, string> = {
  providers: '<circle cx="12" cy="12" r="8"/><path d="M4 12h16"/>', symbols: '<path d="M4 5h16M4 12h16M4 19h16"/>', routing: '<path d="M4 4v16M4 12h16m-5-5 5 5-5 5"/>', sessions: '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M7 3v4M17 3v4M3 10h18"/>', pipeline: '<path d="M3 12h18m-5-5 5 5-5 5"/>', jobs: '<circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2"/>', audit: '<path d="M5 3h14v18H5zM8 8h8M8 12h8M8 16h8"/>',
  dashboard: '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
  directory: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c5 5 5 13 0 18M12 3c-5 5-5 13 0 18"/>',
  market: '<path d="M3 12h3l3-7 4 14 3-7h5"/><path d="M3 4v2M21 18v2"/>',
  candles: '<path d="M6 3v18M18 3v18"/><rect x="3" y="7" width="6" height="9" rx="1"/><rect x="15" y="5" width="6" height="13" rx="1"/>',
  synthetic: '<path d="m12 2 3 7 7 3-7 3-3 7-3-7-7-3 7-3z"/>',
  indicators: '<path d="M4 17 10 7l4 6 6-9"/><path d="M4 21h16"/>',
  intelligence: '<path d="M12 18v4M8 12v8M16 8v12M4 16v4M20 4v16"/>',
  lab: '<path d="M9 3h6M10 3v7l-6 9a2 2 0 0 0 1.7 3h12.6a2 2 0 0 0 1.7-3l-6-9V3"/><path d="M7 16h10"/>',
  runtime: '<path d="m13 2-3 8h8L9 22l2-9H4z"/>',
  releases: '<path d="M12 16V3m-5 5 5-5 5 5"/><path d="M4 16v4h16v-4"/>',
  diagnostics: '<path d="M8 6h13M8 12h13M8 18h13"/><path d="M3 6h.01M3 12h.01M3 18h.01"/>',
  storage: '<ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5v7c0 1.7 4 3 9 3s9-1.3 9-3V5M3 12v7c0 1.7 4 3 9 3s9-1.3 9-3v-7"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l-2.8 2.8a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.6h-4a1.7 1.7 0 0 0-1-1.6 1.7 1.7 0 0 0-1.9.3l-2.8-2.8a1.7 1.7 0 0 0 .3-1.9A1.7 1.7 0 0 0 3 14v-4a1.7 1.7 0 0 0 1.6-1 1.7 1.7 0 0 0-.3-1.9l2.8-2.8a1.7 1.7 0 0 0 1.9.3A1.7 1.7 0 0 0 10 3h4a1.7 1.7 0 0 0 1 1.6 1.7 1.7 0 0 0 1.9-.3l2.8 2.8a1.7 1.7 0 0 0-.3 1.9A1.7 1.7 0 0 0 21 10v4a1.7 1.7 0 0 0-1.6 1z"/>',
  security: '<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/><path d="M12 14v3"/>',
};

function navIcon(view: View): string {
  return `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18"
    viewBox="0 0 24 24" fill="none" stroke="currentColor"
    stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"
    focusable="false" aria-hidden="true">${navIconPaths[view]}</svg>`;
}

function navMarkup(): string {
  return navGroups.map((group) => `
    <div class="ops-nav-group" data-ops-group="${group.items[0].view}" data-collapsed="true">
      <button type="button" class="ops-nav-label ops-workspace-toggle" aria-expanded="true" data-workspace-toggle="${group.items[0].view}">${html(group.label)}</button>
      ${group.items.map((item) => `
        <button type="button" class="ops-nav-item" data-ops-nav="${item.view}" data-search="${html(`${group.label} ${item.label} ${views[item.view].description}`.toLowerCase())}" title="${html(item.label)}" aria-label="${html(item.label)}">
          <span class="ops-nav-icon" aria-hidden="true">${navIcon(item.view)}</span>
          <span>${html(item.label)}</span>
        </button>
      `).join('')}
    </div>
  `).join('');
}

function installShell(): void {
  if (document.querySelector('#ops-sidebar')) return;
  const shell = document.querySelector<HTMLElement>('.shell');
  const topbar = document.querySelector<HTMLElement>('.topbar');
  const grid = document.querySelector<HTMLElement>('main.grid');
  if (!shell || !topbar || !grid) {
    window.setTimeout(installShell, 50);
    return;
  }

  classifyCards();
  // Put repair before configuration, without recreating any control nodes.
  const repair = document.getElementById('historical-repair-card');
  const formation = document.getElementById('candle-timeframes-card');
  if (repair && formation) grid.insertBefore(repair, formation);
  document.body.classList.add('ops-shell-ready');
  shell.classList.add('ops-shell');
  grid.id = 'ops-content-grid';

  const sidebar = document.createElement('aside');
  sidebar.id = 'ops-sidebar';
  sidebar.className = 'ops-sidebar';
  sidebar.innerHTML = `
    <div class="ops-brand">
      <div class="ops-brand-mark">QN</div>
      <div class="ops-brand-copy">
        <strong>QNeXT</strong>
        <span>Operations workspace</span>
      </div>
      <button type="button" id="ops-dock-toggle" class="ops-dock-toggle" aria-label="Collapse navigation" aria-expanded="true" aria-controls="ops-nav-region" title="Collapse navigation (Ctrl/⌘ B)">‹</button>
      <button type="button" id="ops-sidebar-close" class="ops-sidebar-close" aria-label="Close navigation">×</button>
    </div>
    <label class="ops-search" for="ops-nav-search">
      <span aria-hidden="true">⌕</span>
      <input id="ops-nav-search" type="search" autocomplete="off" placeholder="Quick navigation" />
    </label>
    <p id="ops-nav-search-feedback" class="ops-search-feedback" role="status" aria-live="polite" hidden></p>
    <nav id="ops-nav-region" class="ops-nav" aria-label="QNext Admin navigation">
      ${navMarkup()}
    </nav>
    <div class="ops-sidebar-foot">
      <div class="ops-theme-row">
        <span>Appearance</span>
        <div id="ops-theme-host"></div>
      </div>
      <div class="ops-session-profile">
        <span class="ops-session-avatar" aria-hidden="true">QN</span>
        <span class="ops-session-copy"><strong>QNeXT Admin</strong><small>Session protected</small></span>
      </div>
    </div>
  `;

  const main = document.createElement('div');
  main.className = 'ops-main';
  shell.insertBefore(sidebar, shell.firstChild);
  const scrim = document.createElement('button');
  scrim.id = 'ops-nav-scrim';
  scrim.type = 'button';
  scrim.className = 'ops-nav-scrim';
  scrim.setAttribute('aria-label', 'Close mobile navigation');
  scrim.hidden = true;
  shell.insertBefore(scrim, sidebar.nextSibling);
  main.append(topbar, grid);
  const toast = shell.querySelector('#toast');
  shell.insertBefore(main, toast ?? null);

  const heading = topbar.firstElementChild as HTMLElement | null;
  heading?.classList.add('ops-page-heading');
  heading?.querySelector('h1')?.setAttribute('tabindex', '-1');
  if (heading) {
    const eyebrow = heading.querySelector<HTMLElement>('.eyebrow');
    if (eyebrow) eyebrow.textContent = 'QNeXT / Overview';
  }

  const mobileButton = document.createElement('button');
  mobileButton.id = 'ops-sidebar-toggle';
  mobileButton.type = 'button';
  mobileButton.className = 'ops-sidebar-toggle secondary';
  mobileButton.setAttribute('aria-label', 'Toggle navigation');
  mobileButton.setAttribute('aria-controls', 'ops-sidebar');
  mobileButton.setAttribute('aria-expanded', 'false');
  mobileButton.textContent = '☰';
  topbar.prepend(mobileButton);

  const commandButton = document.createElement('button');
  commandButton.type = 'button';
  commandButton.id = 'ops-command-trigger';
  commandButton.className = 'ops-command-trigger secondary';
  commandButton.setAttribute('aria-label', 'Search admin sections');
  commandButton.setAttribute('aria-keyshortcuts', 'Control+K Meta+K');
  commandButton.setAttribute('title', 'Search sections (Ctrl/⌘ K)');
  commandButton.innerHTML = '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" aria-hidden="true"><circle cx="10.8" cy="10.8" r="6.8"/><path d="m16 16 4.4 4.4"/></svg><span>Search sections</span><kbd>⌘/Ctrl K</kbd>';
  heading?.insertAdjacentElement('afterend', commandButton);

  installDashboard(grid);
  installMarketDirectory(grid);
  installEvidencePages(grid);
  installScreenPages(grid, (view) => applyView(view, true));
  sidebar.querySelectorAll<HTMLButtonElement>('[data-workspace-toggle]').forEach(toggle => {
    toggle.addEventListener('click', () => {
      const group = toggle.closest<HTMLElement>('.ops-nav-group');
      if (!group) return;
      const next = group.dataset.collapsed !== 'true';
      group.dataset.collapsed = String(next);
      syncWorkspaceNavigation();
    });
  });
  installNavigation(sidebar, topbar, grid);
  syncScreenPageSections(grid);
  installMutationSync(grid);
}

function installDashboard(grid: HTMLElement): void {
  if (document.querySelector('#ops-dashboard-card')) return;
  const wrapper = document.createElement('div');
  wrapper.innerHTML = systemFlowMarkup().trim();
  const dashboard = wrapper.firstElementChild as HTMLElement;
  grid.prepend(dashboard);
  dashboard.insertAdjacentHTML('afterbegin', `<div class="actions ops-task-links">
    <button type="button" data-dashboard-view="storage">Storage &amp; cleanup</button>
    <button type="button" data-dashboard-view="candles" class="secondary">Repair history</button>
    <button type="button" data-dashboard-view="market" class="secondary">Market health</button>
  </div>`);
  startSystemFlow();
  wireDashboardButtons();
}

function wireDashboardButtons(): void {
  document.querySelectorAll<HTMLButtonElement>('[data-dashboard-view]').forEach((button) => {
    if (button.dataset.opsWired === 'true') return;
    button.dataset.opsWired = 'true';
    button.addEventListener('click', () => {
      const view = button.dataset.dashboardView as View | undefined;
      if (view && views[view]) applyView(view, true);
    });
  });
}

function setMobileNavigation(open: boolean): void {
  const sidebar = document.querySelector<HTMLElement>('#ops-sidebar');
  const toggle = document.querySelector<HTMLButtonElement>('#ops-sidebar-toggle');
  const scrim = document.querySelector<HTMLButtonElement>('#ops-nav-scrim');
  const main = document.querySelector<HTMLElement>('.ops-main');
  const mobile = window.matchMedia('(max-width: 900px)').matches;
  const visible = mobile && open;
  sidebar?.classList.toggle('open', visible);
  if (sidebar) sidebar.inert = mobile && !visible;
  if (main) main.inert = visible;
  if (scrim) scrim.hidden = !visible;
  toggle?.setAttribute('aria-expanded', String(visible));
  document.body.classList.toggle('ops-nav-open', visible);
}

function applyView(view: View, updateHash: boolean): void {
  const meta = views[view];
  const grid = document.querySelector<HTMLElement>('#ops-content-grid');
  if (grid) syncScreenPageSections(grid);
  const changed = document.body.dataset.opsView !== view;
  document.body.dataset.opsView = view;
  selectDirectoryPage(view);
  selectFlowPage(view);
  refreshEvidencePage(view);

  document.querySelectorAll<HTMLElement>('main.grid > [data-ops-view]').forEach((section) => {
    section.hidden = section.dataset.opsView !== view;
  });

  document.querySelectorAll<HTMLButtonElement>('[data-ops-nav]').forEach((button) => {
    const active = button.dataset.opsNav === view;
    button.classList.toggle('active', active);
    if (active) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  });

  if (view === 'directory' || view === 'providers' || view === 'symbols') void refreshMarketDirectory();
  if (changed && view === 'market') document.dispatchEvent(new Event('qnext-market-scope'));
  syncWorkspaceNavigation();
  const heading = document.querySelector<HTMLElement>('.ops-page-heading');
  if (heading) {
    const eyebrow = heading.querySelector<HTMLElement>('.eyebrow');
    if (eyebrow) eyebrow.textContent = 'QNeXT / ' + meta.title;
    const h1 = heading.querySelector('h1');
    const description = heading.querySelector('.muted');
    if (h1) h1.textContent = meta.title;
    if (description) description.textContent = meta.description;
  }

  setMobileNavigation(false);
  if (updateHash) history.replaceState(null, '', `#${view}`);

  // Only an actual route change or user navigation resets page scroll.
  // Background polling/mutation reconciliation must never scroll the operator.
  if (changed) {
    // A route transition should start at the top. Clicking the current route
    // again, refreshing an existing view or changing the URL must not scroll.
    window.requestAnimationFrame(() => {
      if (document.body.dataset.opsView === view) {
        window.scrollTo({ top: 0, left: 0, behavior: 'auto' });
      }
    });
  }
}

function viewFromHash(): View {
  const hash = window.location.hash.replace(/^#/, '') as View;
  return views[hash] ? hash : 'dashboard';
}

// Navigation preferences are deliberately presentation-only. No admin tokens,
// feed state, or server-backed configuration is persisted in browser storage.
const DOCK_PREF_KEY = 'qnext-ops-dock-v1';

function readDockPreference(): boolean {
  try { return window.sessionStorage.getItem(DOCK_PREF_KEY) === 'collapsed'; }
  catch { return false; }
}

function setDockCollapsed(collapsed: boolean, remember = true): void {
  document.body.dataset.opsDock = collapsed ? 'collapsed' : 'expanded';
  const button = document.querySelector<HTMLButtonElement>('#ops-dock-toggle');
  button?.setAttribute('aria-expanded', String(!collapsed));
  button?.setAttribute('aria-label', collapsed ? 'Expand navigation' : 'Collapse navigation');
  button?.setAttribute('title', collapsed ? 'Expand navigation (Ctrl/⌘ B)' : 'Collapse navigation (Ctrl/⌘ B)');
  if (button) button.textContent = collapsed ? '›' : '‹';
  // Do not leave the dock showing an accidentally filtered subset of icons.
  // Search is a temporary navigation aid, not a persistent route setting.
  if (collapsed) {
    const search = document.querySelector<HTMLInputElement>('#ops-nav-search');
    if (search && search.value) {
      search.value = '';
      search.dispatchEvent(new Event('input', { bubbles: true }));
    }
  }
  if (remember) {
    try { window.sessionStorage.setItem(DOCK_PREF_KEY, collapsed ? 'collapsed' : 'expanded'); }
    catch { /* Navigation remains usable when storage is blocked. */ }
  }
}

function syncWorkspaceNavigation(): void {
  const sidebar = document.getElementById('ops-sidebar');
  if (!sidebar) return;
  const query = (sidebar.querySelector<HTMLInputElement>('#ops-nav-search')?.value ?? '').trim().toLowerCase();
  let visible = 0;
  sidebar.querySelectorAll<HTMLElement>('.ops-nav-group').forEach(group => {
    let matching = 0;
    const activeGroup = Boolean(group.querySelector('[aria-current="page"]'));
    const collapsed = !query && !activeGroup && group.dataset.collapsed === 'true'
      && document.body.dataset.opsDock !== 'collapsed';
    group.querySelector<HTMLButtonElement>('[data-workspace-toggle]')?.setAttribute('aria-expanded', String(!collapsed));
    group.querySelectorAll<HTMLButtonElement>('[data-ops-nav]').forEach(button => {
      const match = !query || (button.dataset.search ?? '').includes(query);
      button.hidden = !match || collapsed;
      if (match) matching++;
    });
    group.hidden = matching === 0;
    if (!group.hidden) visible += matching;
  });
  const feedback = sidebar.querySelector<HTMLElement>('#ops-nav-search-feedback');
  if (feedback) {
    feedback.hidden = !query || visible !== 0;
    feedback.textContent = query && visible === 0 ? 'No matching admin sections' : '';
  }
}

function installNavigation(sidebar: HTMLElement, topbar: HTMLElement, grid: HTMLElement): void {
  const activateFromSidebar = (view: View): void => {
    const wasMobileOpen = sidebar.classList.contains('open');
    applyView(view, true);
    if (wasMobileOpen) {
      const title = view === 'dashboard'
        ? document.querySelector<HTMLElement>('#ops-dashboard-card .flow-heading h2')
        : ['directory','providers','symbols'].includes(view) ? document.querySelector<HTMLElement>('#universal-market-directory h2') : view === 'pipeline' ? document.querySelector<HTMLElement>('#ops-dashboard-card .flow-heading h2') : document.querySelector<HTMLElement>('#ops-evidence-' + view + ' h2') ?? document.getElementById('ops-screen-' + view + '-title');
      title?.focus({ preventScroll: true });
    }
  };
  sidebar.querySelectorAll<HTMLButtonElement>('[data-ops-nav]').forEach((button) => {
    button.addEventListener('click', () => {
      const view = button.dataset.opsNav as View;
      const filter = sidebar.querySelector<HTMLInputElement>('#ops-nav-search');
      if (filter) filter.value = '';
      activateFromSidebar(view);
    });
  });

  const search = sidebar.querySelector<HTMLInputElement>('#ops-nav-search');
  const mobileToggle = topbar.querySelector<HTMLButtonElement>('#ops-sidebar-toggle');
  const commandButton = topbar.querySelector<HTMLButtonElement>('#ops-command-trigger');
  setDockCollapsed(readDockPreference(), false);
  sidebar.querySelector<HTMLButtonElement>('#ops-dock-toggle')?.addEventListener('click', () => {
    setDockCollapsed(document.body.dataset.opsDock !== 'collapsed');
  });

  const focusSearch = (): void => {
    if (window.matchMedia('(max-width: 900px)').matches) {
      setMobileNavigation(true);
    } else {
      setDockCollapsed(false);
    }
    search?.focus();
    search?.select();
  };
  commandButton?.addEventListener('click', focusSearch);
  search?.addEventListener('input', syncWorkspaceNavigation);
  search?.addEventListener('keydown', (event) => {
    if (event.key !== 'Enter') return;
    const first = Array.from(sidebar.querySelectorAll<HTMLButtonElement>('[data-ops-nav]')).find((button) => !button.hidden && !button.closest('[hidden]'));
    first?.click();
  });

   document.querySelector<HTMLButtonElement>('#ops-nav-scrim')?.addEventListener('click', () => {
    setMobileNavigation(false);
    mobileToggle?.focus();
  });
  const mobileMedia = window.matchMedia('(max-width: 900px)');
  mobileMedia.addEventListener('change', () => setMobileNavigation(false));
  setMobileNavigation(false);

  mobileToggle?.addEventListener('click', () => {
    const opening = !sidebar.classList.contains('open');
    setMobileNavigation(opening);
    if (opening) search?.focus();
  });
  sidebar.querySelector<HTMLButtonElement>('#ops-sidebar-close')?.addEventListener('click', () => {
    setMobileNavigation(false);
    mobileToggle?.focus();
  });
  document.addEventListener('keydown', (event) => {
    // When the mobile drawer is open, keep keyboard navigation inside it.
    // Main content is inert and remains untouched by live API updates.
    if (event.key === 'Tab' && sidebar.classList.contains('open')) {
      const focusable = Array.from(sidebar.querySelectorAll<HTMLElement>(
        'button:not([disabled]), input:not([disabled]), a[href], select:not([disabled])',
      )).filter((element) => !element.closest('[hidden]') && element.getClientRects().length > 0);
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (first && last && ((event.shiftKey && document.activeElement === first)
        || (!event.shiftKey && document.activeElement === last))) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
        return;
      }
    }
    if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey) {
      if (event.key.toLowerCase() === 'k') {
        event.preventDefault();
        focusSearch();
        return;
      }
      if (event.key.toLowerCase() === 'b') {
        const element = event.target;
        if (element instanceof HTMLElement
          && element.closest('input, textarea, select, [contenteditable="true"]')) {
          return;
        }
        event.preventDefault();
        if (window.matchMedia('(max-width: 900px)').matches) {
          setMobileNavigation(!sidebar.classList.contains('open'));
        } else {
          setDockCollapsed(document.body.dataset.opsDock !== 'collapsed');
        }
        return;
      }
    }
    if (event.key === 'Escape' && sidebar.classList.contains('open')) {
      setMobileNavigation(false);
      mobileToggle?.focus();
    } else if (event.key === 'Escape' && document.activeElement === search) {
      search?.blur();
      commandButton?.focus();
    }
  });
  document.addEventListener('click', (event) => {
    const target = event.target;
    if (target instanceof Node && sidebar.classList.contains('open')
      && !sidebar.contains(target) && !mobileToggle?.contains(target)) {
      setMobileNavigation(false);
    }
  });

  window.addEventListener('hashchange', () => applyView(viewFromHash(), false));
  wireDashboardButtons();
  classifyCards();
  applyView(viewFromHash(), false);

  grid.querySelectorAll<HTMLElement>('.card').forEach((card) => {
    card.classList.add('ops-managed-card');
  });
}

// A live Market Core panel updates many times per minute. Observing the
// entire grid for those inner mutations and reapplying card visibility is
// unnecessary and can disturb scroll anchoring on long admin forms.
function installMutationSync(grid: HTMLElement): void {
  // Only changes to the list of top-level cards require route classification.
  // Inner text updates (telemetry, indicator catalog, editor state) do not.
  const cardObserver = new MutationObserver((mutations) => {
    const addedCard = mutations.some((mutation) =>
      Array.from(mutation.addedNodes).some((node) =>
        node instanceof HTMLElement && node.matches('.card')
      )
    );
    if (!addedCard) return;

    classifyCards();
    syncScreenPageSections(grid);
    const active = (document.body.dataset.opsView as View) || viewFromHash();
    grid.querySelectorAll<HTMLElement>(':scope > .card').forEach((card) => {
      card.classList.add('ops-managed-card');
      const shouldHide = card.dataset.opsView !== active;
      if (card.hidden !== shouldHide) card.hidden = shouldHide;
    });
  });
  cardObserver.observe(grid, { childList: true });

}

installShell();
