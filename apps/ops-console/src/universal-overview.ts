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
    </div>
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
    <p class="universal-note" id="universal-overview-evidence">Awaiting current telemetry. Unknown values are not zero.</p>
  </section>`;
}

export function renderUniversalOverview(feed: FlowFeed | undefined, status: OpsStatus | undefined, statusAt: number, now: number): void {
  const set = (id: string, value: string) => {
    const el = document.getElementById(id);
    if (el && el.textContent !== value) el.textContent = value;
  };
  const freshStatus = status && now - statusAt <= 90000 ? status : undefined;
  set('universal-exchange-count', feed?.markets ? String(new Set(feed.markets.map(m => m.exchange).filter(Boolean)).size) : '—');
  set('universal-provider-count', feed?.telemetry?.providers ? String(Object.keys(feed.telemetry.providers).length) : '—');
  set('universal-runtime-state', freshStatus?.service.state ?? '—');
  const operation = freshStatus?.service.operation;
  set('universal-last-operation', operation ? operation.action + ' · ' + operation.state : 'Review execution receipts');
  set('universal-supervisor', 'Supervisor · ' + (freshStatus?.host.supervisor_identity?.state ?? 'UNVERIFIED'));
  set('universal-client-count', String(feed?.telemetry?.runtime?.broker?.websocket_connections ?? '—'));
  set('universal-overview-evidence', feed ? 'Feed sample available · India session: ' + (feed.telemetry?.system_flow?.market_session?.cash_phase ?? 'Not reported') + '. Crypto session and adapter health are separate.' : 'Feed telemetry unavailable. Unknown values are not zero.');
}
