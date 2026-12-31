import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';

const shell = readFileSync(new URL('../src/admin-shell.ts', import.meta.url), 'utf8');
const style = readFileSync(new URL('../src/admin-workspaces.css', import.meta.url), 'utf8').split('/* Workspace rules, cascade section 2 */')[1].split('/* Workspace rules, cascade section ')[0];
const main = readFileSync(new URL('../src/main.ts', import.meta.url), 'utf8');
const router = readFileSync(new URL('../src/admin-router.ts', import.meta.url), 'utf8');

const flow = readFileSync(new URL('../src/system-flow-dashboard.ts', import.meta.url), 'utf8');
const overview = readFileSync(new URL('../src/universal-overview.ts', import.meta.url), 'utf8');
const directory = readFileSync(new URL('../src/universal-market-directory.ts', import.meta.url), 'utf8');
const design = readFileSync(new URL('../src/universal-console.css', import.meta.url), 'utf8');

describe('QNeXT single operations overview', () => {
  it('retires the unreachable fallback and its telemetry DOM observer', () => {
    expect(shell).toContain('systemFlowMarkup().trim()');
    expect(shell).not.toContain('function dashboardMarkup(');
    expect(shell).not.toContain('dashboardSummaryObserver');
    expect(flow).toContain('universalOverviewMarkup()');
  });
  it('uses runtime evidence and distinguishes unknown values from zero', () => {
    expect(flow).toContain('renderUniversalOverview(liveFeed, opsStatus, identityAt, now, registeredCatalog, lastFeed)');
    expect(overview).toContain('feed?.markets');
    expect(overview).toContain('freshStatus?.service.state');
    expect(overview).toContain('Unknown values are not zero');
    expect(overview).not.toContain('Math.random');
    expect(overview).toContain('statusAt <= now + 5000');
    expect(overview).toContain('feedAt <= now + 5000');
    expect(overview).toContain('universal-readiness');
    expect(flow).toContain('flow-cert-summary');
  });
  it('preserves authenticated APIs, navigation and in-place status updates', () => {
    expect(main).toContain('new OpsAPI');
    expect(router).toContain('ADMIN_BASE');
    expect(shell).toContain('wireDashboardButtons();');
    expect(shell).toContain('window.scrollTo');
    expect(overview).toContain('el.textContent = value');
    expect(directory).toContain('credentials: \'same-origin\'');
    expect(directory).toContain('PAGE_SIZE = 20');
    expect(directory).toContain('Candidate entries require a certified adapter');
  });
  it('retains responsive layouts, accessible navigation and both themes', () => {
    expect(shell).toContain('navIconPaths: Record<View, string>');
    expect(style).toContain('@media (max-width: 700px)');
    expect(style).toContain('@media (prefers-reduced-motion: reduce)');
    expect(design).toContain('@media(max-width:850px)');
    expect(design).toContain('data-qnext-theme="light"');
    expect(design).not.toContain('url(http');
    expect(overview).toContain('aria-label="Market operations overview"');
  });
});
