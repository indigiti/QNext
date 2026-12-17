import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';

const shell = readFileSync(new URL('../src/admin-shell.ts', import.meta.url), 'utf8');
const routeStyles = readFileSync(new URL('../src/admin-route-fixes.css', import.meta.url), 'utf8');
const bootstrap = readFileSync(new URL('../src/admin-bootstrap.ts', import.meta.url), 'utf8');
const indicatorPage = readFileSync(new URL('../src/main.ts', import.meta.url), 'utf8');
const indicatorStyles = readFileSync(new URL('../src/indicator-workspace.css', import.meta.url), 'utf8');

describe('QNeXT admin UX contract', () => {
  it('keeps authentication before mounting the administrative console', () => {
    expect(bootstrap.indexOf("await import('./main')")).toBeGreaterThan(bootstrap.indexOf('adminLoaded = true'));
    expect(bootstrap).toContain('if (session.authenticated)');
  });

  it('does not replace the live overview or scroll during background telemetry refreshes', () => {
    const overview = readFileSync(new URL('../src/universal-overview.ts', import.meta.url), 'utf8');
    expect(overview).toContain('el.textContent = value');
    expect(overview).not.toContain('replaceWith(');
    expect(shell).not.toContain('dashboardSummaryObserver');
    const apply = shell.split('function applyView(view: View, updateHash: boolean): void {')[1]?.split('function viewFromHash(): View {')[0] ?? '';
    expect(apply).toContain('if (changed)');
    expect(apply).not.toContain('if (changed || updateHash)');
    expect(apply).toContain('window.scrollTo');
    const observer = shell.split('function installMutationSync(grid: HTMLElement): void {')[1] ?? '';
    expect(observer).not.toContain('applyView(');
    expect(observer).toContain('cardObserver.observe(grid, { childList: true })');
    expect(observer).not.toContain('subtree: true');
    expect(observer).not.toContain('characterData: true });\n  // Reclassify every card');
  });

  it('uses an independent searchable indicator library and editor with accessible icon-only actions', () => {
    expect(indicatorPage).toContain('id="custom-indicator-search"');
    expect(indicatorPage).toContain('class="indicator-library-pane"');
    expect(indicatorPage).toContain('class="indicator-editor-pane"');
    expect(indicatorPage).toContain('function indicatorActionIcon(');
    expect(indicatorPage).toContain('aria-label="${editLabel}:');
    expect(indicatorPage).toContain('aria-label="${toggleLabel}:');
    expect(indicatorPage).toContain('aria-label="Delete indicator:');
    expect(indicatorPage).toContain('data-indicator-action="toggle"');
    expect(indicatorPage).toContain('data-indicator-action="delete"');
    expect(indicatorPage).not.toContain('>Delete</button>');
    expect(indicatorPage).not.toContain('>Enable</button>');
    expect(indicatorPage).toContain('revealIndicatorEditor();');
    expect(indicatorStyles).toContain('.indicator-icon-action');
    expect(indicatorStyles).toContain('@media (max-width: 960px)');
  });

  it('manages Indie source in the shared library without offering execution', () => {
    expect(indicatorPage).toContain('id="add-indie-indicator"');
    expect(indicatorPage).toContain('id="indie-source-import"');
    expect(indicatorPage).toContain('id="indie-source-export"');
    expect(indicatorPage).toContain("language: 'indie', enabled: false");
    expect(indicatorPage).toContain('enabled.disabled = indie');
    expect(indicatorPage).toContain("if (indicator.kind === 'indie-v5') return;");
    const manifest = readFileSync(new URL('../../workspace/public/api/v1/indicators/index.php', import.meta.url), 'utf8');
    expect(manifest).toContain("if ($kind === 'indie-v5') {");
  });

  it('maintains every administrative view and clear grouped navigation', () => {
    for (const view of ['dashboard', 'market', 'candles', 'synthetic', 'indicators', 'runtime', 'storage', 'diagnostics', 'releases', 'settings', 'security']) {
      expect(shell).toContain(`view: '${view}'`);
    }
    const nav = shell.split('const navGroups:')[1]?.split('function html')[0] ?? '';
    expect([...nav.matchAll(/\{ label: '([^']+)', items:/g)].map(match => match[1])).toEqual([
      'Command Centre', 'Markets', 'Data & Storage', 'Synthetic Engine', 'Indicators', 'System Operations', 'Settings',
    ]);
    expect(shell).not.toContain('data-ops-area=');
    expect(shell).toContain('group.hidden = matching === 0;');
    expect(shell).toContain('data-dashboard-view="storage"');
    expect(shell).toContain('grid.insertBefore(repair, formation)');
    expect(nav).toContain("view: 'storage', label: 'Storage & Cleanup'");
    expect(nav).toContain("view: 'candles', label: 'Repair & History'");
  });

  it('places recording and cleanup controls before advanced settings and does not confuse quarantine with reclaim', () => {
    const storage = indicatorPage.split('id="storage-health-card"')[1]?.split('id="diagnostics-card"')[0] ?? '';
    for (const control of ['policy-stop-recording', 'policy-lean', 'policy-reclaim', 'policy-restart']) {
      expect(storage.indexOf('id="' + control + '"')).toBeGreaterThan(0);
      expect(storage.indexOf('id="' + control + '"')).toBeLessThan(storage.indexOf('id="storage-policy-details"'));
    }
    expect(storage).toContain('Clean unnecessary research');
    expect(storage).toContain('id="policy-cleanup-preview"');
    expect(storage).toContain('id="policy-verify"');
    expect(storage).toContain('id="policy-cleanup-result"');
    expect(indicatorPage).toContain("chart_cleanup: 'verify'");
    expect(storage).toContain('Automatic cleanup writes directly to the separate backup');
    expect(storage).toContain('Uncertified days stay on disk.');
    expect(indicatorPage).toContain('This is an inventory total, not verified removable bytes.');
    expect(indicatorPage).toContain('Last verified retirement reclaimed');
    expect(storage).toContain('Quarantine hides candles from charts but frees no disk space');
    expect(storage).toContain('id="recycle-storage"');
    expect(storage).toContain('id="recycle-storage-status"');
    expect(indicatorPage).toContain('await api.recycleStorage()');
    expect(indicatorPage).toContain('data.manual_actions_enabled ?? data.actions_enabled');
    expect(indicatorPage).toContain('data-dataset-remove');
    // The pure storage renderer now owns the allowlist; retain the same guard.
    const storagePresentation = readFileSync(new URL('../src/storage-presentation.ts', import.meta.url), 'utf8');
    expect(indicatorPage).toContain('datedStorageMarkup(full,');
    expect(storagePresentation).toContain('data-dataset-remove');
    expect(storagePresentation).toContain("key === 'raw' || key === 'options'");
    expect(indicatorPage).toContain('api.removeStorageDay(scope, date, scope)');
    expect(indicatorPage).toContain('maintenance.research_backup_ready === true');
    expect(indicatorPage).toContain("option_sampling: 'off'");
    expect(indicatorPage).toContain('api.saveStoragePolicy({ ...p, expected_version: savedPolicy.version, confirm:');
    expect(indicatorPage).toContain("api.service('restart')");
  });

  it('keeps core storage receipt polling independent of retired research cleanup', () => {
    const storagePoll = indicatorPage.split("pollPage('storage', 15000")[1]?.split("pollPage('market'")[0] ?? '';
    expect(storagePoll).toContain("document.visibilityState !== 'visible'");
    expect(storagePoll).toContain("document.body.dataset.opsView !== 'storage'");
    expect(storagePoll).toContain('storageMutationPending');
    expect(storagePoll).toContain('await loadStorageReceipt()');
    expect(indicatorPage).not.toContain('cleanupVisible(');
  });

  it('defaults to Indian markets and loads other exchanges and detailed telemetry on selection', () => {
    const screens = readFileSync(new URL('../src/admin-screens.ts', import.meta.url), 'utf8');
    const observability = readFileSync(new URL('../src/observability.ts', import.meta.url), 'utf8');
    expect(screens).toContain("document.body.dataset.marketScope = 'india'");
    expect(screens).toContain('id="ops-market-scope"');
    expect(indicatorPage).toContain('id="india-market-summary"');
    expect(indicatorPage).toContain('id="market-technical"');
    expect(indicatorPage).toContain('body.markets ?? []');
    expect(observability).toContain("pollPage('market', 5000");
    expect(observability).toContain('if (technicalOpen()) await refreshObservability()');
    expect(indicatorPage).toContain('id="active-option-recording"');
  });

  it('supports search visibility, keyboard focus and both themes', () => {
    expect(routeStyles).toContain('.ops-nav-item[hidden]');
    expect(routeStyles).toContain('button:focus-visible');
    expect(routeStyles).toContain("data-qnext-theme='light'");
    expect(shell).toContain("event.key === 'Escape'");
    expect(shell).toContain('aria-expanded');
  });
});
