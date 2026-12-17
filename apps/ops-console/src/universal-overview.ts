import type { FlowFeed } from './system-flow-model';
import type { OpsStatus } from './api';

export function universalOverviewMarkup(): string {
  return `<section class="universal-overview" aria-label="Market operations overview">
    <header class="universal-head"><div><p class="eyebrow">Control plane</p><h2>Market operations</h2><p class="muted">Independent exchanges · shared market engine</p></div><button type="button" data-flow-route="directory" class="secondary">Market directory</button></header>
    <div class="universal-kpis">
      <div><small>Reported core exchanges</small><strong id="universal-exchange-count">—</strong><span class="muted">Runtime market configuration</span></div>
      <div><small>Observed provider records</small><strong id="universal-provider-count">—</strong><span class="muted">Not connection count</span></div>
      <div><small>Market Core</small><strong id="universal-runtime-state">—</strong><span class="muted">Authenticated service probe</span></div>
      <div><small>Browser connections</small><strong id="universal-client-count">—</strong><span class="muted">Market Core WebSockets</span></div>
      <div><small>Registered symbols</small><strong id="universal-symbol-count">—</strong><span class="muted">Runtime catalog</span></div>
      <div><small>Persistence queue</small><strong id="universal-pending">—</strong><span class="muted">Pending writes</span></div>
    </div>
    <div class="overview-workspace">
      <section class="overview-market"><header class="universal-head"><h3>Market activity</h3><button class="secondary" data-flow-route="symbols">All symbols</button></header>
      <div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Instrument</th><th>Provider</th><th>Quality</th><th>Last event</th></tr></thead><tbody id="universal-market-activity"></tbody></table></div>
      <p class="universal-note">Enabled core markets and configured direct feeds; missing observations remain visible.</p></section>
      <section class="overview-operations"><h3>Operational controls</h3>
    <div class="universal-workflow" aria-label="System ownership">
      <span>Providers</span><span aria-hidden="true">→</span><span>Go Market Core</span><span aria-hidden="true">→</span><span>Canonical candles</span><span aria-hidden="true">→</span><span>Storage / Vela</span>
    </div>
    <div class="universal-quick">
      <button type="button" data-flow-route="jobs"><strong>Operations &amp; jobs</strong><small id="universal-last-operation">Review execution receipts</small></button>
      <button type="button" data-flow-route="runtime"><strong>System health</strong><small id="universal-supervisor">Supervisor identity unverified</small></button>
      <button type="button" data-flow-route="market"><strong>Markets &amp; symbols</strong><small>Manage enabled market routes</small></button>
      <button type="button" data-flow-route="candles"><strong>Candle history</strong><small>1s / 5s / 1m and recovery</small></button>
      <button type="button" data-flow-route="storage"><strong>Storage &amp; retention</strong><small>Inspect verified inventory</small></button>
      <button type="button" data-flow-route="routing"><strong>Provider routing</strong><small>Credentials and configuration</small></button>
    </div>
    </section></div>
    <p class="universal-note" id="universal-overview-evidence">Awaiting current telemetry. Unknown values are not zero.</p>
  </section>`;
}

export function renderUniversalOverview(feed: FlowFeed | undefined, status: OpsStatus | undefined, statusAt: number, now: number, catalog?: readonly { instrument_id: string }[]): void {
  const set = (id: string, value: string) => {
    const el = document.getElementById(id);
    if (el && el.textContent !== value) el.textContent = value;
  };
  const freshStatus = status && now - statusAt <= 90000 ? status : undefined;
  const exchanges = new Set((feed?.markets ?? []).map(m => m.exchange).filter(Boolean));
  for (const direct of feed?.direct_feeds?.feeds ?? []) {
    if (direct.spec.enabled && direct.exchange) exchanges.add(direct.exchange);
  }
  set('universal-exchange-count', feed ? String(exchanges.size) : '—');
  set('universal-provider-count', feed?.telemetry?.providers ? String(Object.keys(feed.telemetry.providers).length) : '—');
  set('universal-runtime-state', freshStatus?.service.state ?? '—');
  const operation = freshStatus?.service.operation;
  set('universal-last-operation', operation ? operation.action + ' · ' + operation.state : 'Review execution receipts');
  set('universal-supervisor', 'Supervisor · ' + (freshStatus?.host.supervisor_identity?.state ?? 'UNVERIFIED'));
  set('universal-client-count', String(feed?.telemetry?.runtime?.broker?.websocket_connections ?? '—'));
  set('universal-symbol-count', String(catalog?.length ?? '—'));
  set('universal-pending', String(feed?.telemetry?.runtime?.history?.persistence?.pending ?? '—'));
  const body = document.getElementById('universal-market-activity');
  if (body) {
    // Core markets first, including missing observations. Never fill the
    // landing page with alphabetically first transient option legs.
    const ids = new Set<string>();
    for (const market of feed?.markets ?? []) {
      ids.add(market.underlying_instrument_id);
      ids.add(market.synthetic_instrument_id);
      // Preserve configured SYN+ visibility before its first observation.
      if (market.syn_plus_instrument_id) ids.add(market.syn_plus_instrument_id);
      else if (market.syn_plus_instrument_id === undefined && market.symbol === 'NIFTY') ids.add('QNEXT:NIFTY-SYN+');

    }
    for (const id of Object.keys(feed?.telemetry?.synthetics ?? {})) ids.add(id);
    for (const direct of feed?.direct_feeds?.feeds ?? []) if(direct.spec.enabled) ids.add(direct.spec.instrument_id);
    const directByID = new Map<string, NonNullable<NonNullable<FlowFeed['direct_feeds']>['feeds']>[number]>();
    for (const item of feed?.direct_feeds?.feeds ?? []) {
      if (!directByID.has(item.spec.instrument_id)) directByID.set(item.spec.instrument_id, item);
    }
    const values = [...ids].filter(Boolean).slice(0,32).map(id=>{
      const tick=feed?.telemetry?.instruments?.[id];
      const syn=feed?.telemetry?.synthetics?.[id];
      const at=tick?.last_event_time_ms ?? syn?.snapshot_at_ms;
      const direct = directByID.get(id);
      return [id,tick?.provider ?? direct?.provider ?? '—',direct?.active === false ? 'UNAVAILABLE' : tick?.quality ?? syn?.quality ?? '—',
        at && Number.isFinite(at) ? new Date(at).toLocaleString() : '—'];
    });
    const rows = body.children;
    const sameShape = values.length > 0
      ? rows.length === values.length && values.every((row, i) =>
          rows[i]!.children.length === row.length && rows[i]!.children[0]?.textContent === row[0])
      : rows.length === 1 && rows[0]!.children.length === 1 &&
          rows[0]!.children[0]?.textContent === 'No instrument telemetry available';
    if (sameShape) {
      for (let i = 0; i < values.length; i++) {
        const cells = rows[i]!.children;
        for (let j = 1; j < values[i]!.length; j++) {
          const cell = cells[j]!;
          const value = values[i]![j]!;
          if (cell.textContent !== value) cell.textContent = value;
        }
      }
    } else {
      const fragment = document.createDocumentFragment();
      for (const valuesRow of values.length ? values : [['No instrument telemetry available']]) {
        const tr = document.createElement('tr');
        for (const value of valuesRow) {
          const td = document.createElement('td');
          td.textContent = value;
          if (!values.length) td.colSpan = 4;
          tr.append(td);
        }
        fragment.append(tr);
      }
      body.replaceChildren(fragment);
    }
  }
  set('universal-overview-evidence', feed ? 'Feed sample available · inspect each instrument’s session and adapter evidence separately.' : 'Feed telemetry unavailable. Unknown values are not zero.');
}
