// One deadline scheduler. Hidden pages have no periodic wakeups.
type Poll = {view: string; interval: number; load: () => Promise<void>; due: number; pending: boolean; visible: boolean};
const tasks = new Set<Poll>();
let installed = false;
let timer: ReturnType<typeof setTimeout> | undefined;

function tick(): void {
  clearTimeout(timer);
  timer = undefined;
  const now = Date.now();
  const visibleView = document.visibilityState === 'visible' ? document.body.dataset.opsView : undefined;
  let next = Infinity;
  for (const task of tasks) {
    const visible = visibleView === task.view;
    if (!visible) { task.visible = false; continue; }
    if (!task.visible) { task.visible = true; task.due = 0; }
    if (task.pending) continue;
    if (now < task.due) { next = Math.min(next, task.due); continue; }
    task.pending = true;
    let launched = false;
    void Promise.resolve().then(() => {
      // Navigation or disposal can win the race before this queued read starts.
      if (!tasks.has(task) || document.visibilityState !== 'visible' ||
          document.body.dataset.opsView !== task.view) return;
      launched = true;
      return task.load();
    }).catch(() => {
      // Each page owns its error state. Never retry mutations.
    }).finally(() => {
      task.pending = false;
      task.due = launched ? Date.now() + task.interval : 0;
      if (tasks.has(task)) tick();
    });
  }
  if (Number.isFinite(next)) timer = setTimeout(tick, Math.max(1, next - Date.now()));
}

export function pollPage(view: string, interval: number, load: () => Promise<void>): () => void {
  const task: Poll = {view, interval, load, due: 0, pending: false, visible: false};
  tasks.add(task);
  if (!installed) {
    installed = true;
    document.addEventListener('visibilitychange', tick);
    new MutationObserver(tick).observe(document.body, {attributes: true, attributeFilter: ['data-ops-view']});
  }
  tick();
  return () => { tasks.delete(task); tick(); };
}
