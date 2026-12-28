/// <reference types="vite/client" />
import templateSource from '../src/indicator-templates.ts?raw';
import workspaceSource from '../src/main.ts?raw';
import runtimeSource from '../src/vela-runtime.ts?raw';
import lightweightSource from '../src/charts/lightweight-workspace.ts?raw';
import { describe, expect, it } from 'vitest';

// Guard the two workspace integration contracts that caused user-visible regressions.
// Browser pointer tests remain part of staging smoke, because Vitest is DOM-free here.
describe('public chart toolbar integration', () => {
  it('renders Symbol Search as an icon-only action with its accessible label', () => {
    expect(workspaceSource).toContain("label:'Symbol Search',icon:'qnext-symbol-search',iconOnly:true");
  });

  it('keeps the standard Vela timeframe and candle-style entry points', () => {
    expect(workspaceSource).toContain("'symbol', 'timeframes', 'style', 'layout', 'indicators', 'qnext.indicator.templates', 'undo-redo'");
  });

  it('enables native layouts only in the production workspace', () => {
    expect(workspaceSource).toContain("layout: indicatorLabMode ? false : '1'");
    expect(workspaceSource).toContain("left: indicatorLabMode ? ['qnext.symbol.search', 'symbol', 'timeframes', 'style', 'indicators', 'undo-redo']");
  });

  it('registers the template action before creating Vela and includes its stylesheet', () => {
    expect(workspaceSource).toContain("import './indicator-templates.css'");
    expect(workspaceSource.indexOf('registerIndicatorTemplates(() => workspace)')).toBeLessThan(workspaceSource.indexOf('new VelaWorkspace('));
  });

  it('renders the Templates action as an icon with its accessible label', () => {
    expect(templateSource).toContain("label: 'Templates',");
    expect(templateSource).toContain("icon: 'qnext-indicator-templates',\n    iconOnly: true,");
  });

  it('places chart alert On/Off next to the native Alerts bell, ahead of Screen Awake', () => {
    expect(workspaceSource).toContain("'alerts', 'qnext.alerts.toggle', 'qnext.screen-awake.toggle', 'qnext.zoom.open'");
  });

  it('does not import or mount retired research observers on production charts', () => {
    expect(workspaceSource).not.toContain('mountIntelligenceLabBridge(');
    expect(workspaceSource).not.toContain('mountIntelligenceLabShadowBridge');
    expect(runtimeSource).not.toContain('intelligence-lab-shadow-bridge');
    expect(lightweightSource).not.toContain('QNextPaperMarkerClient');
    expect(lightweightSource).not.toContain('refreshPaperMarkers(');
  });
});
