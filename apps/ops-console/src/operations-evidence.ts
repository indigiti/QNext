import { OpsAPI } from './api';
const api = new OpsAPI({base:window.__QNEXT_OPS_CONFIG__?.apiBase});
export function installEvidencePages(grid: HTMLElement) {
  for (const [id,title] of [['jobs','Operations & scheduled jobs'],['audit','Audit log']]) {
    const panel = document.createElement('section');
    panel.className = 'card universal-directory';
    panel.dataset.opsView = id; panel.id = 'ops-evidence-'+id; panel.hidden = true;
    panel.innerHTML = `<header class="universal-head"><h2 tabindex="-1">${title}</h2><button type="button" class="secondary">Refresh</button></header><p class="muted" role="status"></p><div class="universal-table-wrap"><table class="universal-table"><thead></thead><tbody></tbody></table></div>`;
    panel.querySelector('button')!.onclick = () => refreshEvidencePage(id);
    grid.append(panel);
  }
}
export async function refreshEvidencePage(view: string) {
  const panel = document.getElementById('ops-evidence-'+view);
  if (!panel) return;
  const button = panel.querySelector('button')!, status = panel.querySelector('p')!, body = panel.querySelector('tbody')!;
  if (button.disabled) return;
  button.disabled = true; status.textContent = 'Loading…';
  let rows: string[][] = [];
  try {
    if (view === 'audit') {
      const result = await api.auditLog();
      rows = [['UTC','Method','Operation','HTTP status'],...result.events.map(x=>[x.at,x.method,x.operation,String(x.http_status)])];
      status.textContent = 'Recent API mutation responses only. Not a historical or tamper-proof audit.';
    } else {
      const [runtime, cleanup, feed, storage, repair] = await Promise.allSettled([
        api.status(), api.storageOperation(), api.feedStatus(), api.storagePolicy(),
        api.historicalRepairStatus(),
      ]);
      const raw = feed.status === 'fulfilled' && feed.value.ok ? feed.value.body : undefined;
      const maintenance = storage.status === 'fulfilled' ? storage.value.maintenance : undefined;
      const repairBody = repair.status === 'fulfilled' && repair.value.ok ? repair.value.body : undefined;
      const command = runtime.status === 'fulfilled' ? runtime.value.service.operation : undefined;
      const recycle = cleanup.status === 'fulfilled' ? cleanup.value.manual_remove : undefined;
      const dispatch = cleanup.status === 'fulfilled' ? cleanup.value.recycle_dispatch : undefined;
      rows = [
        ['Operation','Observed state / last evidence','Workspace'],
        ['Runtime command', command ? [command.action, command.state, command.request_id, command.checked_at].join(' · ') : 'No command receipt observed', 'runtime'],
        ['Supervisor', runtime.status === 'fulfilled' ? [runtime.value.host.cronControl ? 'Heartbeat active' : 'Heartbeat unavailable', runtime.value.host.supervisor_identity?.state ?? 'UNVERIFIED'].join(' · ') : 'Unavailable', 'runtime'],
        ['History cleanup', recycle ? [recycle.state, String(recycle.deleted_files ?? 0) + ' files', String(recycle.reclaimed_bytes ?? 0) + ' allocated bytes', recycle.error, recycle.checked_at].filter(Boolean).join(' · ') : 'No deletion receipt observed', 'storage'],
        ['Cleanup worker', dispatch ? [dispatch.state, dispatch.checked_at].filter(Boolean).join(' · ') : 'Not observed', 'storage'],
        ['Storage maintenance', maintenance ? [maintenance.state, maintenance.checked_at].filter(Boolean).join(' · ') : 'Not observed', 'storage'],
        ['Raw retention', raw?.raw_retention ? [raw.raw_retention.mode, raw.raw_retention.last_run_at].filter(Boolean).join(' · ') : 'Not observed', 'storage'],
        ['Historical repair', repairBody ? (repairBody.running ? 'RUNNING' : repairBody.last_error ? 'FAILED · ' + repairBody.last_error : repairBody.completed_at_ms ? 'Reported complete · ' + new Date(repairBody.completed_at_ms).toISOString() : 'No completion reported') : 'Unavailable', 'candles'],
        ['NSE minute sync', raw?.nse_1m ? (raw.nse_1m.enabled ? 'Enabled · ' + String(raw.nse_1m.refresh_interval_seconds ?? 'unknown') + 's' : 'Disabled') : 'Not observed', 'market'],
      ];
      status.textContent = 'Latest observed operation results. Open the owning workspace to run or recover an action; API acceptance is not completion.';
    }
    const head = panel.querySelector('thead')!;
    const heading = document.createElement('tr');
    for (const value of rows[0] ?? []) { const cell = document.createElement('th'); cell.scope = 'col'; cell.textContent = value; heading.append(cell); }
    head.replaceChildren(heading);
    body.replaceChildren(...rows.slice(1).map((values)=>{
      const tr = document.createElement('tr');
      for (const [column, value] of values.entries()) {
        const td = document.createElement('td');
        if (view === 'jobs' && column === 2) {
          const link = document.createElement('button');
          link.type = 'button'; link.className = 'secondary'; link.textContent = 'Open';
          link.setAttribute('aria-label', 'Open ' + values[0] + ' workspace');
          link.onclick = () => document.querySelector<HTMLButtonElement>('[data-ops-nav="' + value + '"]')?.click();
          td.append(link);
        } else td.textContent = value;
        tr.append(td);
      }
      return tr;
    }));
  } catch {status.textContent='Evidence unavailable'; body.replaceChildren(); panel.querySelector('thead')!.replaceChildren();}
  finally {button.disabled=false;}
}
