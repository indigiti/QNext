import { OpsAPI } from './api';
const api = new OpsAPI({base:window.__QNEXT_OPS_CONFIG__?.apiBase, fetcher:(input,init) => fetch(input,{...init,signal:AbortSignal.timeout(10000)})});
const jobs = ['Supervisor heartbeat','Raw retention','Storage maintenance','Historical repair','NSE minute sync'];
let serial = 0;
export function installEvidencePages(grid: HTMLElement) {
  for (const [id,title] of [['jobs','Scheduled jobs'],['audit','Audit log']]) {
    const panel = document.createElement('section');
    panel.className = 'card universal-directory';
    panel.dataset.opsView = id; panel.id = 'ops-evidence-'+id; panel.hidden = true;
    panel.innerHTML = `<header class="universal-head"><h2 tabindex="-1">${title}</h2><button type="button" class="secondary">Refresh</button></header><p class="muted" role="status"></p><div class="universal-table-wrap"><table class="universal-table"><tbody></tbody></table></div>`;
    panel.querySelector('button')!.onclick = () => refreshEvidencePage(id);
    grid.append(panel);
  }
}
export async function refreshEvidencePage(view: string) {
  const panel = document.getElementById('ops-evidence-'+view);
  if (!panel) return;
  const request = ++serial, button = panel.querySelector('button')!, status = panel.querySelector('p')!, body = panel.querySelector('tbody')!;
  if (button.disabled) return;
  button.disabled = true; status.textContent = 'Loading…';
  let rows: string[][] = [];
  try {
    if (view === 'audit') {
      const result = await api.auditLog();
      rows = [['UTC','Method','Operation','HTTP status'],...result.events.map(x=>[x.at,x.method,x.operation,String(x.http_status)])];
      status.textContent = 'Recent API mutation responses only. Not a historical or tamper-proof audit.';
    } else {
      const [diag,feed,storage,repair] = await Promise.allSettled([api.diagnostics(),api.feedStatus(),api.storagePolicy(),api.historicalRepairStatus()]);
      const raw = feed.status==='fulfilled' && feed.value.ok ? feed.value.body : undefined;
      const maintenance = storage.status==='fulfilled' ? storage.value.maintenance : undefined;
      const repairBody = repair.status==='fulfilled' && repair.value.ok ? repair.value.body : undefined;
      rows = [['Job','Observed state / last evidence'],...jobs.map((name,i)=>[name,[
        diag.status==='fulfilled' ? diag.value.cronHeartbeatAt : null,
        raw?.raw_retention ? [raw.raw_retention.mode,raw.raw_retention.last_run_at].filter(Boolean).join(' · ') : null,
        maintenance ? [maintenance.state,maintenance.checked_at].filter(Boolean).join(' · ') : null,
        repairBody ? (repairBody.running?'Running':repairBody.completed_at_ms?new Date(repairBody.completed_at_ms).toISOString():'No completion reported'):null,
        raw?.nse_1m ? (raw.nse_1m.enabled?'Enabled · '+String(raw.nse_1m.refresh_interval_seconds??'unknown')+'s':'Disabled'):null
      ][i] || 'Not observed'])];
      status.textContent = 'Read-only runtime evidence. Schedules are not editable here.';
    }
    if (request !== serial) return;
    body.replaceChildren(...rows.map((values,i)=>{
      const tr=document.createElement('tr'); for(const value of values){const td=document.createElement(i?'td':'th');td.textContent=value;tr.append(td);}return tr;
    }));
  } catch {status.textContent='Evidence unavailable'; body.replaceChildren();}
  finally {button.disabled=false;}
}
