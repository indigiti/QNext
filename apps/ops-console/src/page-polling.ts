// One scheduler for page-local background reads. Do not start a second request
// when the previous one is still active. Route entry triggers an immediate read.
type Poll = { view: string; interval: number; load: () => Promise<void>; due: number; pending: boolean; visible: boolean };
const tasks = new Set<Poll>();
let installed = false;

function tick(): void {
  const now = Date.now();
  for (const task of tasks) {
    const visible = document.visibilityState === 'visible' && document.body.dataset.opsView === task.view;
    if (!visible) { task.visible = false; continue; }
    if (!task.visible) { task.visible = true; task.due = 0; }
    if (task.pending || now < task.due) continue;
    task.pending = true;
    void Promise.resolve().then(task.load).catch(() => {
      // Each page owns its visible error state; polling never retries mutations.
    }).finally(() => { task.pending = false; task.due = Date.now() + task.interval; });
  }
}

export function pollPage(view: string, interval: number, load: () => Promise<void>): () => void {
  const task: Poll = { view, interval, load, due: 0, pending: false, visible: false };
  tasks.add(task);
  if (!installed) {
    installed = true;
    window.setInterval(tick, 1000);
    document.addEventListener('visibilitychange', tick);
    new MutationObserver(tick).observe(document.body, { attributes: true, attributeFilter: ['data-ops-view'] });
  }
  tick();
  return () => { tasks.delete(task); };
}
