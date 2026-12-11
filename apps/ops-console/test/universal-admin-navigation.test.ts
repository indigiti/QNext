import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
const source = (name:string) => readFileSync(new URL('../src/'+name,import.meta.url),'utf8');
describe('universal admin route contract',()=>{
  it('preserves the 13 primary areas and separates shared request owners',()=>{
    const shell=source('admin-shell.ts'),router=source('admin-router.ts');
    for(const view of ['dashboard','runtime','directory','providers','symbols','routing','sessions','pipeline','candles','storage','jobs','settings','audit']){
      expect(shell).toContain("view: '"+view+"'");
      expect(router).toContain(view+":");
    }
    expect(source('universal-market-directory.ts')).toContain('host.dataset.opsView = view');
    expect(source('system-flow-dashboard.ts')).toContain("['dashboard','pipeline'].includes");
    expect(source('main.ts')).toContain('id="session-policy-card"');
    expect(source('operations-evidence.ts')).toContain('api.auditLog()');
  });
  it('allows the shared flow panel on the pipeline route',()=>{
    const css=source('admin-route-fixes.css');
    expect(css).toContain('body:not([data-ops-view="dashboard"]):not([data-ops-view="pipeline"]) #ops-dashboard-card');
    expect(css).toContain('body[data-ops-view="pipeline"] #ops-dashboard-card');
  });
  it('retains rewritten deep links and original directory/runtime aliases',()=>{
    const router=source('admin-router.ts'),rewrite=readFileSync(new URL('../public/.htaccess',import.meta.url),'utf8');
    for(const route of ['exchanges','data-providers','all-symbols','provider-routing','market-sessions','data-pipeline','scheduled-jobs','audit-log','system-health','market-directory','runtime']){
      expect(router).toContain("'"+route+"'");
      expect(rewrite).toContain(route);
    }
  });
});
