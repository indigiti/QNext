// Shared structural treatment for every authenticated specialist admin page.
// No telemetry requests, polling, broker operations, or chart elements are
// created by this module. It preserves existing card nodes and listeners.
export type ScreenRoute =
  | 'routing' | 'sessions' | 'market' | 'candles' | 'synthetic' | 'indicators' | 'lab'
  | 'intelligence' | 'runtime' | 'storage' | 'diagnostics'
  | 'releases' | 'settings' | 'security';

export type ScreenPlan = {
  route: ScreenRoute;
  title: string;
  tone: 'sky' | 'lime' | 'coral' | 'violet';
};

export const screenPlans: readonly ScreenPlan[] = [
  { route: 'routing', title: 'Provider routing', tone: 'sky' },
  { route: 'sessions', title: 'Market sessions', tone: 'sky' },
  { route: 'market', title: 'Live market & subscriptions', tone: 'sky' },
  { route: 'candles', title: 'Repair & candle settings', tone: 'sky' },
  { route: 'synthetic', title: 'SYN+ health & evaluation', tone: 'lime' },
  { route: 'indicators', title: 'Indicators & Pine', tone: 'lime' },
  { route: 'lab', title: 'Intelligence Lab', tone: 'violet' },
  { route: 'intelligence', title: 'Quant models', tone: 'violet' },
  { route: 'runtime', title: 'Services & runtime', tone: 'coral' },
  { route: 'storage', title: 'Storage & cleanup', tone: 'sky' },
  { route: 'diagnostics', title: 'Diagnostics & logs', tone: 'coral' },
  { route: 'releases', title: 'Deployment & rollback', tone: 'coral' },
  { route: 'settings', title: 'Workspace & broker settings', tone: 'lime' },
  { route: 'security', title: 'Security & access', tone: 'violet' },
];

const textSafe = (value: string): string => value.replace(/&/g, '&amp;')
  .replace(/</g, '&lt;').replace(/>/g, '&gt;')
  .replace(/"/g, '&quot;').replace(/'/g, '&#039;');

function decorateLegacyCard(card: HTMLElement): void {
  // These two legacy panels lack the header/action structure used elsewhere.
  // Move only their existing headings; forms, handlers and API bindings stay put.
  if (card.id !== 'release-card' && card.id !== 'broker-secrets-card') return;
  if (card.querySelector(':scope > .card-head')) return;
  const headline = card.querySelector<HTMLElement>(':scope > h2');
  if (!headline) return;
  const eyebrow = card.querySelector<HTMLElement>(':scope > p.eyebrow');
  const detail = card.querySelector<HTMLElement>(':scope > p.muted');
  const head = document.createElement('div');
  head.className = 'card-head ops-card-head';
  const body = document.createElement('div');
  head.append(body);
  card.prepend(head);
  if (eyebrow) body.append(eyebrow);
  body.append(headline);
  if (detail) body.append(detail);
}

function createFrame(plan: ScreenPlan): HTMLElement {
  const section = document.createElement('section');
  section.className = 'ops-screen-frame';
  section.id = 'ops-screen-' + plan.route;
  section.dataset.opsView = plan.route;
  section.dataset.opsTone = plan.tone;
  section.hidden = true;
  section.setAttribute('aria-labelledby', section.id + '-title');

  section.innerHTML = `
    <h2 class="ops-compact-title" id="${section.id}-title" tabindex="-1">${textSafe(plan.title)}</h2>
    ${plan.route === 'market' ? `<label class="ops-market-scope">Market <select id="ops-market-scope"><option value="india">India · NSE / BSE</option><option value="other">Other exchanges · OKX</option><option value="nse-minute">Other NSE symbols · 1m</option></select></label>` : ''}
    <div class="ops-screen-toolbar">
      <nav class="ops-screen-sections" aria-label="${textSafe(plan.route)} page sections" hidden></nav>
    </div>
  `;

  if (plan.route === 'market') {
    document.body.dataset.marketScope = 'india';
    section.querySelector<HTMLSelectElement>('#ops-market-scope')?.addEventListener('change', event => {
      document.body.dataset.marketScope = (event.target as HTMLSelectElement).value;
      document.dispatchEvent(new Event('qnext-market-scope'));
    });
  }
  section.addEventListener('click', (event) => {
    if (!(event.target instanceof Element)) return;
    const jump = event.target.closest<HTMLButtonElement>('[data-ops-jump]');
    if (!jump) return;
    const anchor = jump.dataset.opsJump;
    if (!anchor) return;
    const target = document.getElementById(anchor);
    if (!target || target.hidden) return;
    target.scrollIntoView({ behavior: 'auto', block: 'start' });
    const heading = target.querySelector<HTMLElement>('h2, h3');
    if (heading) {
      heading.tabIndex = -1;
      heading.focus({ preventScroll: true });
    }
  });
  return section;
}

export function installScreenPages(grid: HTMLElement, _navigate: (route: ScreenRoute) => void): void {
  if (grid.querySelector(':scope > #ops-screen-market')) return;
  const fragment = document.createDocumentFragment();
  for (const plan of screenPlans) fragment.append(createFrame(plan));
  // Screen frames remain sibling elements to the original .card nodes.
  // Existing admin widgets and late-loaded modules require this invariant.
  grid.insertBefore(fragment, grid.querySelector(':scope > .card'));
}

export function syncScreenPageSections(grid: HTMLElement): void {
  const grouped = new Map<string, HTMLElement[]>();
  for (const card of grid.querySelectorAll<HTMLElement>(':scope > .card')) {
    const route = card.dataset.opsView ?? '';
    const group = grouped.get(route);
    if (group) group.push(card);
    else grouped.set(route, [card]);
  }
  for (const plan of screenPlans) {
    const frame = grid.querySelector<HTMLElement>('#ops-screen-' + plan.route);
    const nav = frame?.querySelector<HTMLElement>('.ops-screen-sections');
    if (!nav) continue;
    const cards = grouped.get(plan.route) ?? [];
    const summary: Array<{ id: string; title: string }> = [];

    cards.forEach((card, i) => {
      card.classList.add('ops-screen-card');
      card.dataset.opsTone = plan.tone;
      if (!card.id) card.id = 'ops-workspace-' + plan.route + '-' + String(i + 1);
      decorateLegacyCard(card);
      const heading = card.querySelector<HTMLElement>(':scope > .card-head h2, :scope > h2, h2');
      const title = heading?.textContent?.trim() || 'Workspace section ' + String(i + 1);
      summary.push({ id: card.id, title });
    });

    const signature = JSON.stringify(summary);
    if (nav.dataset.opsSignature === signature) continue;
    nav.dataset.opsSignature = signature;
    nav.replaceChildren();
    for (const entry of summary) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'ops-section-link';
      button.dataset.opsJump = entry.id;
      button.title = 'Jump to ' + entry.title;
      const label = document.createElement('span');
      label.textContent = entry.title;
      button.append(label);
      nav.append(button);
    }
    nav.hidden = summary.length <= 1 || plan.route === 'market';
  }
}
