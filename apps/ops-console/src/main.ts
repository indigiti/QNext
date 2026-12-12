import {
  OpsAPI,
  type FeedStatusResponse,
  type HistoricalRepairResult,
  type HistoricalRepairStatusResponse,
  type OpsStatus,
  type RuntimeDiagnostics,
  type StorageHealthSnapshot,
  type StorageDayInventory,
  type ServiceAction,
  type CustomIndicator,
} from './api';
import { coreRecordingSelection } from './core-recording-profile';
import { filterStorageDates } from './storage-date-filter';
import { pollPage } from './page-polling';
import './style.css';
import './indicator-workspace.css';

declare global {
  interface Window {
    __QNEXT_OPS_CONFIG__?: {
      apiBase?: string;
    };
  }
}

const root = document.querySelector<HTMLDivElement>('#app');
if (!root) {
  throw new Error('QNext Ops Console root not found');
}

const runtime = window.__QNEXT_OPS_CONFIG__ ?? {};
const api = new OpsAPI({ base: runtime.apiBase });

root.innerHTML = `
  <div class="shell">
    <header class="topbar">
      <div>
        <p class="eyebrow">QNext</p>
        <h1>Operations Console</h1>
        <p class="muted">Restricted deployment and runtime control plane</p>
      </div>
      <div class="auth admin-session">
        <span class="admin-session-state"><span class="admin-session-dot"></span>Authenticated</span>
        <button id="admin-logout" class="secondary" type="button">Sign out</button>
      </div>
    </header>

    <main class="grid">
      <section class="card span-2">
        <div class="card-head">
          <div>
            <p class="eyebrow">Runtime</p>
            <h2>Market Core</h2>
          </div>
          <button id="refresh">Refresh</button>
        </div>
        <div id="runtime-status" class="status-grid"></div>
        <p id="runtime-operation-result" role="status" aria-live="polite">Checking runtime operation status…</p>
        <div id="cron-setup" class="cron-setup" hidden>
          <strong>Cloudways Cron Supervisor</strong>
          <p class="muted">Add this once in Cloudways → Cron Job Management → Advanced. QNext will then manage Start / Stop / Restart without PHP process functions.</p>
          <code id="cron-command"></code>
          <button id="copy-cron" class="secondary">Copy cron entry</button>
        </div>
        <div class="actions">
          <button data-service="start">Start</button>
          <button data-service="restart">Restart</button>
          <button data-service="stop" class="danger">Stop</button>
          <button id="smoke" class="secondary">Run smoke test</button>
        </div>
      </section>

      <section class="card">
        <p class="eyebrow">Release</p>
        <h2>Deploy / rollback</h2>
        <div id="release-status" class="stack"></div>
        <div class="actions vertical">
          <select id="release-select"></select>
          <button id="activate">Activate selected release</button>
          <button id="rollback" class="secondary">Rollback previous</button>
        </div>
      </section>

      <section class="card span-3" id="storage-health-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Data lifecycle</p>
            <h2>Storage &amp; cleanup</h2>
            <p class="muted">30-day rolling history · online recycle · protected Keep dates</p>
          </div>
          <div class="actions"><button id="recycle-storage" class="danger" type="button" disabled>Recycle expired history</button>
          <button id="refresh-storage" class="secondary" type="button">Refresh storage</button></div>
        </div>
        <div id="storage-health-summary" class="status-grid" aria-live="polite">Loading storage information…</div>
        <div class="storage-recycle-panel">
          <div class="storage-recycle-head"><h3>Cleanup progress</h3><strong id="recycle-state">Checking</strong></div>
          <div class="status-grid" id="recycle-metrics">
            <div><span>Files removed</span><strong id="recycle-files">—</strong></div>
            <div><span>Allocated bytes removed</span><strong id="recycle-bytes">—</strong></div>
            <div><span>Keep history from (UTC)</span><strong id="recycle-cutoff">—</strong></div>
            <div><span>Supervisor</span><strong id="recycle-worker">Checking</strong></div>
          </div>
          <p id="recycle-storage-status" role="status" aria-live="polite">Checking cleanup state…</p>
          <p id="recycle-dispatch-status" class="muted"></p>
          <p>Active options: <strong id="active-option-recording">Checking</strong> · Raw capture: <strong id="active-raw-capture">Checking</strong></p>
        </div>
        <details class="storage-advanced" id="storage-candle-details" open><summary>Inspect history by date and symbol</summary>
        <div class="card-head storage-days-heading">
          <div>
            <p class="eyebrow">History inventory</p>
            <h2>Inspect expired data</h2>
            <p class="muted">Keep protects selected dates. Remove permanently deletes intraday history older than 10 UTC days, including protected core candles. Expired dates can be removed online; retained candle dates need stopped maintenance. Quarantine hides candles from charts but frees no disk space.</p>
          </div>
          <label class="storage-symbol-picker">Symbol key
            <select id="storage-symbol-select" aria-label="Choose stored symbol"></select>
          </label>
        </div>
        <p class="muted" id="candle-expiry-state">30-day intraday expiry requires certified activation. Date filtering is a preview.</p>
        <div class="status-grid">
          <label>Period <select id="storage-days-period"><option value="older" selected>Expired: older than 30 days (UTC)</option><option value="recent">Retained: last 30 days (UTC)</option><option value="all">All available dates</option><option value="custom">Custom date range (UTC)</option></select></label>
          <label>From <input type="date" id="storage-days-from" disabled/></label>
          <label>To <input type="date" id="storage-days-to" disabled/></label>
        </div>
        <div id="storage-dated-datasets" class="storage-table-wrap">Awaiting dated inventory…</div>
        <h3>Selected symbol history</h3>
        <p id="storage-days-selection" role="status" aria-live="polite"></p>
        <div id="storage-days-notes" class="muted">Choose a symbol to inspect its stored dates.</div>
        <div id="storage-days-list" class="storage-table-wrap"></div>
        </details>
        <details class="storage-advanced"><summary>Optional recording and verified research cleanup</summary>
        <div class="storage-task">
          <h3>1. Verify saved 1s / 5s / 1m candles</h3>
          <button id="policy-verify" type="button" disabled>Stop &amp; verify candles</button>
          <p id="policy-verification" role="status">Verify each historical option day before cleanup.</p>
          
          <p id="policy-recording-state" role="status">Loading saved recording policy…</p>
          <div class="actions">
            <button type="button" id="policy-stop-recording" disabled>Stop optional recording</button>
            <button type="button" id="policy-lean" class="secondary" disabled>Apply Lean Mode</button>
            <button type="button" id="policy-restart" class="secondary" disabled>Restart to activate</button>
          </div>
          <p class="muted">Preserves live SYN/SYN+, candles and recovery journals. Raw age scanning does not delete files.</p>
        </div>
        <div class="storage-task">
          <h3>2. Clean unnecessary research</h3>
          <p id="policy-cleanup-preview" class="muted">Checking optional research inventory…</p>
          <p id="policy-cleanup-state" role="status">Checking cleanup requirements…</p>
          <div class="actions">
            <button id="policy-reclaim" type="button" disabled>Clean unnecessary research</button>
            <button id="policy-cancel-clean" type="button" class="secondary" disabled>Cancel cleanup</button>
            <button id="policy-refresh" type="button" class="secondary">Refresh cleanup status</button>
          </div>
          <p class="muted">Only optional 1s/15s option snapshots are targeted. Automatic cleanup writes directly to the separate backup if available, otherwise keeps a verified local compressed archive. Uncertified days stay on disk.</p>
          <h3>3. Confirm results</h3><p id="policy-cleanup-result" role="status">No cleanup completed.</p>
          <div id="storage-raw-retention" class="muted" aria-live="polite">Raw capture cleanup status is loading…</div>
        </div>
        </details>
        <p id="policy-message" role="status" aria-live="polite"></p>
        <details class="storage-advanced" id="storage-policy-details"><summary>Advanced retention settings</summary>
        <p class="muted">Changes to raw retention and sampling apply after restart. Log rotation and research retirement require a stopped runtime.</p>
        <div class="status-grid">
          <label><input id="policy-daily-recycle" type="checkbox"/> Automatically recycle expired history daily (30 days, online)</label>
          <label>Raw capture <select id="policy-capture"><option value="inherit">Inherit runtime</option><option value="off">OFF</option><option value="on">Market Core ON</option></select></label>
          <label>Raw retention <select id="policy-raw"><option value="inherit">Inherit runtime</option><option value="0">No automatic expiry</option><option value="7">7 days</option><option value="15">15 days</option><option value="30">30 days</option><option value="90">90 days</option></select></label>
          <label>Option research sampling <select id="policy-sampling"><option value="inherit">Inherit runtime</option><option value="1s+15s">1s + 15s</option><option value="15s">15s only</option><option value="off">OFF — no optional snapshots</option></select></label>
          <label><input id="policy-archive" type="checkbox"/> Stage verified research archives</label>
          <label>Archive after <select id="policy-archive-days"><option value="7">7 days</option><option value="15">15 days</option><option value="30">30 days</option><option value="90">90 days</option></select></label>
          <label><input id="policy-retire" type="checkbox"/> Auto-retire verified, externally backed-up research while stopped</label>
          <label><input id="policy-logs" type="checkbox"/> Rotate and compress closed logs</label>
          <label><input id="policy-log-expiry" type="checkbox"/> Expire verified log archives</label>
          <label>Log archive retention <select id="policy-log-days"><option value="7">7 days</option><option value="15">15 days</option><option value="30">30 days</option><option value="90">90 days</option></select></label>
          <label>Retired Lab quarantine <select id="policy-lab-retention"><option value="off">Disabled</option><option value="30">30 idle days</option><option value="90">90 idle days</option></select></label>
          <label>Dormant Quant generation quarantine <select id="policy-quant-retention"><option value="off">Disabled</option><option value="30">30 idle days</option><option value="90">90 idle days</option></select></label>
          <label>Warning % <input id="policy-warning" type="number" min="50" max="98" value="80"/></label>
          <label>Critical % <input id="policy-critical" type="number" min="51" max="99" value="90"/></label>
        </div>
        <div class="actions"><button id="policy-save" type="button" class="secondary" disabled>Save storage policy</button></div>
        <details><summary>Technical maintenance details</summary><pre id="policy-output" aria-live="polite">Loading storage policy…</pre></details>
        </details>
        <details class="storage-advanced"><summary>Storage breakdown by dataset and timeframe</summary>
          <div id="storage-health-notes" class="muted"></div>
          <div id="storage-health-categories"></div>
        </details>
        <details class="storage-advanced"><summary>Unused research experiments &amp; backed-up data</summary>
        <p class="muted">Preview then quarantine selected data. Stop runtime and external intelligence jobs before resetting or restoring. Production models, certified and Shadow-Live experiments are protected. Quarantine does not reclaim disk space.</p>
        <div class="status-grid">
          <label>Module <select id="intelligence-cleanup-scope"><option value="quant">Quant Intelligence</option><option value="lab">Intelligence Lab</option></select></label>
          <label>Lab experiment ID <input id="intelligence-cleanup-experiment" type="text" maxlength="96" list="cleanup-experiment-options" placeholder="Choose an experiment"/><datalist id="cleanup-experiment-options"></datalist></label>
          <label>Quarantine batch ID <input id="intelligence-cleanup-batch" type="text" maxlength="32"/></label>
        </div>
        <div class="actions">
          <button type="button" class="secondary" id="intelligence-cleanup-preview">Preview cleanup</button>
          <button type="button" class="secondary" id="intelligence-cleanup-status">Check result</button>
          <button type="button" class="secondary" id="intelligence-cleanup-reset" disabled>Quarantine data</button>
          <button type="button" class="secondary" id="intelligence-cleanup-restore">Restore batch</button>
          <button type="button" class="secondary" id="intelligence-cleanup-purge">Delete backed-up batch permanently</button>
        </div>
        <pre id="intelligence-cleanup-output" aria-live="polite">No cleanup requested.</pre>
        </details>

      </section>

      <section class="card span-3" id="diagnostics-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Diagnostics</p>
            <h2>Market Core runtime</h2>
          </div>
          <button id="refresh-diagnostics" class="secondary">Refresh diagnostics</button>
        </div>
        <div id="diagnostics-meta" class="status-grid diagnostics-meta"></div>
        <details class="diagnostics-log-wrap"><summary>Recent runtime log</summary>
          <div class="line">
            <span class="muted">Recent Market Core log</span>
            <button id="copy-diagnostics" class="secondary compact">Copy</button>
          </div>
          <pre id="diagnostics-log">No runtime log available yet.</pre>
        </details>
      </section>

      <section class="card span-3" id="feed-status-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Market feed</p>
            <h2>NSE / BSE market status</h2>
          </div>
          <button id="refresh-feed" class="secondary">Refresh feed</button>
        </div>
        <p id="india-session" role="status">Waiting for market session…</p>
        <div id="india-market-summary" aria-live="polite"></div>
        <details id="market-technical" class="storage-advanced"><summary>Technical feed details</summary>
        <div id="feed-summary" class="status-grid feed-summary"></div>
        <div id="feed-providers" class="feed-provider-grid"></div>
        <div class="actions feed-actions">
          <button id="probe-stream" class="secondary">Probe WSS</button>
          <span id="browser-transport-status" class="muted">Browser transport: probing...</span>
        </div>
        <div class="actions feed-actions">
          <button id="verify-dhan" class="secondary">Verify Dhan standby</button>
          <span id="dhan-standby-result" class="muted">Configure Dhan credentials, restart Market Core, then verify standby readiness.</span>
        </div>
        </details>
        <details id="market-candle-health" class="storage-advanced"><summary>Inspect selected symbol candle health (5s)</summary></details>
      </section>

      <section class="card span-3" id="active-markets-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Subscriptions</p>
            <h2>Enable / disable NSE &amp; BSE markets</h2>
            <p class="muted">Enable only the index + synthetic pairs you need. Disabled pairs create no live index subscription, option basket, or synthetic calculation.</p>
          </div>
          <button id="reload-active-markets" class="secondary">Reload</button>
        </div>
        <div id="active-markets-grid" class="market-toggle-grid"></div>
        <div class="actions">
          <button id="nifty-only" class="secondary">NIFTY only</button>
          <button id="enable-all-markets" class="secondary">Enable all</button>
          <button id="save-active-markets">Save settings</button>
          <button type="button" class="secondary" data-open-runtime>Apply saved settings</button>
          <span id="active-markets-note" class="muted">At least one market must remain active.</span>
        </div>
      </section>

      <section class="card span-3" id="okx-gold-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Gold &amp; Commodities · OKX</p>
            <h2>XAUUSD X-Perpetual feed</h2>
            <p class="muted">USD-denominated gold derivative. Actual exchange trade volume; this is not an OTC spot/MT5 XAUUSD quote.</p>
          </div>
          <button id="refresh-okx-gold" class="secondary" type="button">Refresh</button>
        </div>
        <div class="okx-gold-admin">
          <label class="market-toggle">
            <input id="okx-gold-enabled" type="checkbox" disabled />
            <span><strong>OKX XAUUSD</strong><small id="okx-gold-setting-label">Checking release support…</small></span>
          </label>
          <div class="okx-gold-detail">
            <div id="okx-gold-runtime-status" role="status" aria-live="polite">Loading Market Core status…</div>
            <div id="okx-gold-last-trade" class="muted">Last trade: —</div>
            <div id="okx-gold-message" class="muted">A supported Market Core build is required.</div>
          </div>
        </div>
        <div class="actions">
          <button id="save-okx-gold" type="button" disabled>Save &amp; restart Market Core</button>
          <span class="muted">This briefly reconnects existing NSE/BSE feeds. OFF is the default. No trading API key is needed.</span>
        </div>
      </section>

      <section class="card span-3" id="okx-swap-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Gold &amp; Commodities · OKX</p>
            <h2>XAU-USDT-SWAP perpetual feed</h2>
            <p class="muted">USDT-settled gold perpetual (0.001 XAU per contract at verification). Distinct prices and exchange volume from XAUUSD X-Perp.</p>
          </div>
          <button id="refresh-okx-swap" class="secondary" type="button">Refresh</button>
        </div>
        <div class="okx-swap-admin">
          <label class="market-toggle">
            <input id="okx-swap-enabled" type="checkbox" disabled />
            <span><strong>OKX XAU-USDT-SWAP</strong><small id="okx-swap-setting-label">Checking release support…</small></span>
          </label>
          <div class="okx-swap-detail">
            <div id="okx-swap-runtime-status" role="status" aria-live="polite">Loading Market Core status…</div>
            <div id="okx-swap-last-trade" class="muted">Last trade: —</div>
            <div id="okx-swap-message" class="muted">A supported Market Core build is required.</div>
          </div>
        </div>
        <div class="actions">
          <button id="save-okx-swap" type="button" disabled>Save &amp; restart Market Core</button>
          <span class="muted">This briefly reconnects existing NSE/BSE feeds. OFF is the default. No trading API key is needed.</span>
        </div>
      </section>

      <section class="card span-3" id="symbol-universes-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Symbol directory</p>
            <h2>Other NSE symbols (1m)</h2>
            <p class="muted">Additional NSE stocks and indices use completed 1m history. Manage the configured watchlist in Settings.</p>
          </div>
          <button id="refresh-symbol-universes" class="secondary" type="button">Refresh</button>
        </div>
        <div class="qnext-symbol-universes">
          <section class="qnext-symbol-universe" aria-labelledby="qnext-nse-minute-universe-title">
            <div class="qnext-symbol-universe-heading">
              
              <h3 id="qnext-nse-minute-universe-title">Other NSE Symbols · 1m</h3>
              <p>Only explicitly enabled NSE stocks and additional indices. Historical updates every five minutes when the collector is enabled—no live tick subscriptions.</p>
            </div>
            <div id="qnext-nse-minute-universe-status" class="muted" role="status">Waiting for Market Core status.</div>
            <ul id="qnext-nse-minute-universe-list" class="qnext-symbol-universe-list"></ul>
          </section>
        </div>
      </section>

      <section class="card span-3" id="candle-timeframes-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Candles</p>
            <h2>Candle recording</h2>
            <p class="muted">1s optional; 5s and 1m protected. Higher intervals remain configurable until canonical-only storage is certified.</p>
          </div>
          <button id="reload-candle-timeframes" class="secondary">Reload</button>
        </div>
        <div id="candle-timeframes-grid" class="recording-policy"></div>
        <details><summary>1s recording by Indian symbol</summary><p class="muted">Global 1s must be enabled. 5s / 1m remain protected. Historical data is retained.</p><div id="core-recording-symbols" class="market-toggle-grid"></div></details>
        <div class="actions">
          <button id="candle-defaults" class="secondary">Use defaults</button>
          <button id="candle-core-profile" class="secondary" type="button" disabled>Enable 1s / 5s / 1m</button>
          <button id="save-candle-timeframes">Save settings</button>
          <button type="button" class="secondary" data-open-runtime>Apply saved settings</button>
          <span class="muted">Save then apply in System Health. Preset adds core intervals without removing existing history.</span>
        </div>
      </section>

      <section class="card span-3" id="chart-timeframes-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Chart Display</p>
            <h2>Chart visibility</h2>
            <p class="muted">Choose toolbar intervals. This does not change candle recording.</p>
          </div>
          <button id="reload-chart-timeframes" class="secondary">Reload</button>
        </div>
        <div id="chart-timeframes-grid" class="market-toggle-grid"></div>
        <div class="actions">
          <button id="chart-defaults" class="secondary">Use defaults</button>
          <button id="save-chart-timeframes">Save settings</button>
          <button type="button" class="secondary" data-open-runtime>Apply saved settings</button>
          <span class="muted">Hiding an interval does not stop recording.</span>
        </div>
      </section>

      <section class="card span-3" id="historical-repair-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">History</p>
            <h2>Historical recovery</h2>
            <p class="muted">Repairs active cash-index history. 1m is canonical for minute/hour/day rollups; weekly/monthly data uses Upstox historical V3. Seconds remain live-only because the provider does not expose historical second candles.</p>
          </div>
          <button id="refresh-history-repair" class="secondary">Refresh status</button>
        </div>
        <div id="historical-repair-status" class="status-grid"></div>
        <label>Cash index <select id="repair-market"><option value="">All active cash indices</option></select></label>
        <label><input id="repair-intraday" type="checkbox" checked/> Intraday only (faster; excludes weekly/monthly provider requests)</label>
        <div class="actions history-repair-actions">
          <button data-history-days="3" class="secondary">Repair 3 days</button>
          <button data-history-days="7" class="secondary">Repair 7 days</button>
          <button data-history-days="15" class="secondary">Repair 15 days</button>
          <button data-history-days="30">Repair 30 days</button>
        </div>
        <p class="muted">Repair uses enabled cash-index sources; it does not reconstruct missing synthetic prices or second candles from minute bars. Startup reconciles 3 days. Missing bars are inserted and corrections are revision-aware.</p>
        <div id="historical-repair-result" class="history-repair-result muted">No manual repair run in this session.</div>
      </section>


      <section class="card span-3" id="custom-indicators-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Charts</p>
            <h2>Custom Indicators</h2>
            <p class="muted">Native and Pine run locally. Indie source is edited here and validated in the official IDE.</p>
          </div>
          <div class="actions indicator-head-actions">
            <button id="add-pine-indicator" type="button">+ Add Pine Script</button>
            <button id="add-indie-indicator" type="button" class="secondary">+ Add Indie Script</button>
            <button id="reload-custom-indicators" type="button" class="secondary">Reload</button>
          </div>
        </div>
        <div class="actions">
          <button id="indicator-lab-open" type="button" class="secondary" aria-expanded="false" aria-controls="indicator-lab-host">Open test chart</button>
          <a href="https://charting.com/platform" target="_blank" rel="noopener noreferrer">Official Indie IDE</a>
        </div>
        <div id="indicator-lab-host" hidden>
          <p class="muted">Historical Vela test chart. Select a symbol and add an enabled Pine/native companion. Indie itself does not execute here. Production layout and live collection are unchanged.</p>
        </div>
        <div class="indicator-workspace">
          <section class="indicator-library-pane" aria-labelledby="indicator-library-title">
            <div class="indicator-pane-heading">
              <div>
                <p class="eyebrow">Your library</p>
                <h3 id="indicator-library-title">Saved indicators</h3>
              </div>
              <span class="indicator-library-count" id="custom-indicator-count" aria-live="polite">Loading</span>
            </div>
            <label class="indicator-library-search" for="custom-indicator-search">
              <span class="sr-only">Search saved indicators</span>
              <input id="custom-indicator-search" type="search" placeholder="Search indicators…" autocomplete="off" />
            </label>
            <div id="custom-indicator-list" class="custom-indicator-list"></div>
          </section>
          <section class="indicator-editor-pane" aria-labelledby="indicator-editor-title">
            <div class="indicator-pane-heading">
              <div>
                <p class="eyebrow">Script editor</p>
                <h3 id="indicator-editor-title">New Pine indicator</h3>
              </div>
              <span class="indicator-editor-kind">Pine v6 / Indie v5 / QNext native</span>
            </div>
            <form id="custom-indicator-form" class="indicator-form">
          <input type="hidden" name="editingId" />
          <div class="indicator-form-grid">
            <label><span>Name</span><input name="name" placeholder="My Pine Indicator" required /></label>
            <label><span>ID</span><input name="id" placeholder="my-pine-indicator" pattern="[a-z0-9][a-z0-9-]{0,63}" required /></label>
            <label><span>Kind</span><select name="kind" id="custom-indicator-kind">
              <option value="pine-v6">Pine Script v6</option>
              <option value="indie-v5">Indie Script v5 (source only)</option>
              <option value="adaptive-ema-qalg">Adaptive EMA [QALG]</option>
            </select></label>
            <label class="checkbox-field"><span>Enabled</span><input name="enabled" type="checkbox" checked /></label>
          </div>

          <div id="pine-script-settings" class="indicator-kind-panel">
            <div class="line">
              <div>
                <strong id="script-source-label">Pine Script v6 source</strong>
                <div class="muted" id="script-source-help">Paste an indicator() or strategy() script beginning with //@version=6.</div>
              </div>
              <span id="script-runtime-badge" class="badge good">WEB WORKER</span>
            </div>
            <textarea id="pine-script-editor" name="script" class="pine-code-editor" spellcheck="false" autocapitalize="off" autocomplete="off"></textarea>
            <p id="pine-runtime-note" class="muted pine-license-note">Runtime: @luxalgo/vela-pinets + PineTS (AGPL-3.0-only). QNext stores your source file-backed and publishes enabled scripts under Indicators → QNext.</p>
            <div id="indie-source-actions" hidden>
              <p class="muted">Source only. Header and size checks are not compilation. Validate externally with the official Indie compiler; never run as Python or Pine.</p>
              <label>Import Indie source <input id="indie-source-import" type="file" accept=".indie,.py,.txt,text/plain"/></label>
              <button type="button" id="indie-source-export" class="secondary">Export source</button>
              <a href="https://charting.com/docs/indie/Overview" target="_blank" rel="noopener noreferrer">Indie documentation</a>
            </div>
          </div>

          <div id="native-indicator-settings" class="indicator-kind-panel" hidden>
            <div class="indicator-form-grid">
              <label><span>Price Source</span><select name="priceSource">
                <option value="close">close</option><option value="open">open</option><option value="high">high</option><option value="low">low</option>
                <option value="hl2">hl2</option><option value="hlc3">hlc3</option><option value="ohlc4">ohlc4</option>
              </select></label>
              <label><span>EMA Length</span><input name="emaLength" type="number" min="1" max="1000" value="20" /></label>
              <label><span>SD Lookback</span><input name="lookbackPeriod" type="number" min="2" max="1000" value="30" /></label>
              <label><span>SD Multiplier</span><input name="stddevMultiplier" type="number" min="0.1" max="20" step="0.1" value="2" /></label>
              <label><span>ATR Length</span><input name="atrLength" type="number" min="1" max="1000" value="14" /></label>
              <label><span>ATR Multiplier</span><input name="atrMultiplier" type="number" min="0.1" max="20" step="0.1" value="1.5" /></label>
              <label><span>Up Color</span><input name="upColor" type="color" value="#00ffaa" /></label>
              <label><span>Down Color</span><input name="downColor" type="color" value="#ff0000" /></label>
              <label class="checkbox-field"><span>Color Bars</span><input name="colorBars" type="checkbox" checked /></label>
            </div>
          </div>

          <div class="indicator-form-grid">
            <label><span>Attribution</span><input name="attribution" placeholder="Author / source" /></label>
            <label><span>License</span><input name="license" placeholder="e.g. MPL-2.0" /></label>
            <label><span>License URL</span><input name="licenseUrl" placeholder="https://..." /></label>
          </div>
          <label><span>Description</span><input name="description" placeholder="What this indicator does" /></label>
          <div class="actions indicator-editor-actions">
            <button type="submit" id="save-custom-indicator">Add Pine indicator</button>
            <button type="button" id="cancel-custom-indicator" class="secondary">Reset</button>
          </div>
            </form>
          </section>
        </div>
      </section>

      <section class="card">
        <p class="eyebrow">Secrets</p>
        <h2>Broker credentials</h2>
        <p class="muted">Values are write-only. Existing secrets are never returned by the API.</p>
        <form id="secret-form" class="stack">
          <input name="UPSTOX_ACCESS_TOKEN" type="password" placeholder="Upstox access token" />
          <input name="DHAN_CLIENT_ID" type="password" placeholder="Dhan client ID" />
          <input name="DHAN_ACCESS_TOKEN" type="password" placeholder="Dhan access token" />
          <button type="submit">Save provided secrets</button>
        </form>
      </section>

      <section class="card span-2">
        <div class="card-head">
          <div>
            <p class="eyebrow">Configuration</p>
            <h2>Market configuration</h2>
          </div>
          <button id="load-config" class="secondary">Reload</button>
        </div>
        <details><summary>Advanced market configuration (JSON)</summary>
        <textarea id="config-editor" spellcheck="false"></textarea>
        <div class="actions">
          <button id="save-config">Validate & save</button>
        </div>
        </details>
      </section>
      <section class="card span-3" id="session-policy-card">
        <div class="card-head">
          <div>
            <p class="eyebrow">Exchange rules</p>
            <h2>Derivative session policy</h2>
            <p class="muted">NSE/BSE shared derivative and index expiry closes. Future dates only; historical rules are immutable. Verify the loaded policy version before the effective date.</p>
          </div>
          <button id="session-policy-reload" class="secondary" type="button">Reload policy</button>
        </div>
        <pre id="session-policy-status" aria-live="polite">Not loaded</pre>
        <form id="session-policy-form" class="stack">
          <label>Effective date (IST)<input name="effective_from" type="date" required /></label>
          <label>Derivative close (IST)<input name="close" type="time" min="15:30" max="15:59" value="15:45" required /></label>
          <label>Index expiry close (IST)<input name="expiry" type="time" min="15:30" max="15:59" value="15:30" required /></label>
          <label>Official exchange notice<input name="source" type="text" maxlength="512" required /></label>
          <button type="submit" disabled>Append future rule</button>
        </form>
        <hr />
        <form id="session-calendar-form" class="stack">
          <p class="muted">Extend a segment using its complete officially published holiday list. Do not guess dates; special trading sessions are not supported by this form.</p>
          <label>Exchange segment<select name="calendar_id"><option>NSE_EQ</option><option>NSE_FO</option><option>BSE_EQ</option><option>BSE_FO</option></select></label>
          <label>Year<input name="year" type="number" min="2027" max="2036" value="2027" required /></label>
          <label>Official notice<input name="source" type="text" maxlength="512" required /></label>
          <label>Holiday list (one YYYY-MM-DD,Name per line)<textarea name="holidays" rows="8" required></textarea></label>
          <button type="submit" disabled>Append calendar year</button>
        </form>
        <div class="card-head">
          <p class="muted">Rollback only the last future entry. Active and historical rules cannot be removed.</p>
          <button id="rollback-session-rule" class="secondary" type="button" disabled>Undo last future rule</button>
          <button id="rollback-calendar-year" class="secondary" type="button" disabled>Undo last future calendar</button>
        </div>
      </section>
    </main>

    <div id="toast" role="status" aria-live="polite"></div>
  </div>
`;

function toast(message: string, error = false) {
  const el = document.querySelector<HTMLDivElement>('#toast')!;
  el.textContent = message;
  el.className = error ? 'show error' : 'show';
  window.setTimeout(() => {
    el.className = '';
  }, 4500);
}

function badge(ok: boolean, label: string) {
  return `<span class="badge ${ok ? 'good' : 'bad'}">${label}</span>`;
}

let runtimeCommandPending = false;
function renderStatus(status: OpsStatus) {
  const runtimeStatus = document.querySelector<HTMLDivElement>('#runtime-status')!;
  runtimeStatus.innerHTML = `
    <div><span>Service</span><strong>${storageEscape(status.service.state)}</strong></div>
    <div><span>/health</span>${badge(status.marketCore.health.ok, status.marketCore.health.ok ? 'PASS' : 'FAIL')}</div>
    <div><span>/ready</span>${badge(status.marketCore.ready.ok, status.marketCore.ready.ok ? 'PASS' : 'FAIL')}</div>
    <div><span>/version</span>${badge(status.marketCore.version.ok, status.marketCore.version.ok ? 'PASS' : 'FAIL')}</div>
    <div><span>Storage</span><strong>${storageEscape(status.storageRoot)}</strong></div>
    <div><span>Config</span><strong>${storageEscape(status.configPath)}</strong></div>
    <div><span>Control</span>${badge(status.host.controlMode !== 'setup', status.host.controlMode.toUpperCase())}</div>
    <div><span>Cron supervisor</span>${badge(status.host.cronControl, status.host.cronControl ? 'PASS' : (status.host.processControl ? 'N/A' : 'SETUP'))}</div>
    <div><span>Helper</span>${badge(status.host.helperAvailable, status.host.helperAvailable ? 'PASS' : 'FAIL')}</div>
  `;

  const releaseStatus = document.querySelector<HTMLDivElement>('#release-status')!;
  releaseStatus.innerHTML = `
    <div class="line"><span>Current</span><strong>${storageEscape(status.release.current ?? 'none')}</strong></div>
    <div class="line"><span>Mode</span><strong>${storageEscape(status.release.mode ?? 'staged')}</strong></div>
    <div class="line"><span>Available</span><strong>${status.release.available.length}</strong></div>
  `;

  const select = document.querySelector<HTMLSelectElement>('#release-select')!;
  const activate = document.querySelector<HTMLButtonElement>('#activate')!;
  const rollback = document.querySelector<HTMLButtonElement>('#rollback')!;
  const directMode = status.release.mode === 'direct';

  const priorRelease = select.value;
  select.replaceChildren(...status.release.available.map(version => new Option(version, version)));
  select.value = status.release.available.includes(priorRelease) ? priorRelease : status.release.current ?? '';
  const releaseBlocked = directMode || !status.host.processControl || !status.host.helperAvailable;
  select.disabled = releaseBlocked || status.release.available.length === 0;
  activate.disabled = select.disabled;
  rollback.disabled = releaseBlocked || status.release.available.length < 2;
  const releaseReason = directMode ? 'Use DigiOps for direct deployments' : releaseBlocked ? 'Direct helper control unavailable' : '';
  activate.title = releaseReason;
  rollback.title = releaseReason || (rollback.disabled ? 'No alternate release available' : '');

  const operation = status.service.operation;
  const pendingOperation = operation?.state === 'QUEUED' || operation?.state === 'RUNNING';
  const receipt = document.getElementById('runtime-operation-result')!;
  const identity = status.host.supervisor_identity?.state ?? 'UNVERIFIED';
  receipt.textContent = `Desired: ${status.service.desired_state ?? 'unknown'} · Supervisor identity: ${identity}` + (operation ? ` · ${operation.action}: ${operation.state} · ID ${operation.request_id.slice(0, 12)} · ${operation.checked_at}` : ' · No tracked operation');
  const serviceReady =
    (status.host.processControl || status.host.cronControl) && status.host.helperAvailable;
  document.querySelectorAll<HTMLButtonElement>('[data-service]').forEach((button) => {
    button.disabled = !serviceReady || pendingOperation || runtimeCommandPending;
    button.title = !serviceReady ? 'Configure runtime control first' : pendingOperation ? 'A runtime operation is pending' : '';
  });

  const cronSetup = document.querySelector<HTMLDivElement>('#cron-setup')!;
  const cronCommand = document.querySelector<HTMLElement>('#cron-command')!;
  cronSetup.hidden = status.host.processControl || status.host.cronControl;
  cronCommand.textContent = status.host.cronCommand;

  if (!status.host.helperAvailable) {
    toast('QNext runtime helper is missing from the private deployment payload.', true);
  } else if (!status.host.processControl && !status.host.cronControl) {
    toast('One-time setup: add the Cloudways cron supervisor entry shown under Runtime.', true);
  }
}

function ageLabel(atMS?: number) {
  if (!atMS || atMS <= 0) return 'never';
  const age = Math.max(0, Date.now() - atMS);
  if (age < 1000) return '<1s ago';
  if (age < 60_000) return `${Math.floor(age / 1000)}s ago`;
  if (age < 3_600_000) return `${Math.floor(age / 60_000)}m ago`;
  return `${Math.floor(age / 3_600_000)}h ago`;
}

function feedState(atMS?: number) {
  if (!atMS || atMS <= 0) return { ok: false, label: 'WAITING' };
  return Date.now() - atMS <= 30_000
    ? { ok: true, label: 'LIVE' }
    : { ok: false, label: 'STALE' };
}

function formatPrice(value?: number) {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—';
  return value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

function renderNSEMinuteUniverse(feed?: FeedStatusResponse['body']): void {
  const status = document.querySelector<HTMLElement>('#qnext-nse-minute-universe-status');
  const list = document.querySelector<HTMLUListElement>('#qnext-nse-minute-universe-list');
  if (!status || !list) return;
  list.replaceChildren();
  const watchlist = feed?.nse_1m;
  if (!watchlist?.enabled) {
    status.textContent = 'Collector disabled or unavailable. Configure nse_1m_symbols and QNEXT_NSE_1M_SYNC=1 in Market Core staging.';
    return;
  }
  const entries = watchlist.symbols ?? [];
  status.textContent = `${entries.length} configured · Historical 1m · ${watchlist.refresh_interval_seconds ?? 300}s refresh (not live ticks)`;
  if (entries.length === 0) {
    status.textContent = 'Collector enabled, but no NSE 1m symbols are configured.';
    return;
  }
  const istTime = (timestamp?: number): string => timestamp
    ? new Intl.DateTimeFormat('en-IN', {
      timeZone: 'Asia/Kolkata', dateStyle: 'short', timeStyle: 'short',
    }).format(timestamp) + ' IST'
    : 'Awaiting first sync';
  for (const entry of entries) {
    const row = document.createElement('li');
    row.className = 'qnext-nse-minute-row';
    const title = document.createElement('span');
    title.className = 'qnext-nse-minute-name';
    title.textContent = entry.symbol;
    const meta = document.createElement('span');
    meta.className = 'qnext-nse-minute-meta';
    meta.textContent = `${entry.asset_class === 'index' ? 'Index · price only' : 'Equity · traded volume'} · Latest successful check: ${istTime(entry.last_success_ms)}`;
    const note = document.createElement('small');
    note.className = 'qnext-nse-minute-status';
    note.textContent = entry.last_error
      ? `Provider error: ${entry.last_error}`
      : entry.last_success_ms ? `Scanned ${entry.scanned} · Added ${entry.missing} · Corrected ${entry.corrected}` : 'Awaiting data';
    if (entry.last_error) row.classList.add('qnext-nse-minute-error');
    row.append(title, meta, note);
    list.append(row);
  }
}

function renderIndiaMarketStatus(response: FeedStatusResponse): void {
  const target = document.getElementById('india-market-summary')!;
  const session = document.getElementById('india-session')!;
  const body = response.ok ? response.body : undefined;
  if (!body) {
    session.textContent = 'Market feed unavailable';
    target.textContent = response.error ?? 'No runtime observation';
    return;
  }
  const marketSession = body.telemetry?.system_flow?.market_session;
  session.textContent = marketSession ? 'Cash session (IST): ' + (marketSession.cash_phase ?? 'Unknown') + ' · ' + (marketSession.date_ist ?? 'Unknown') + ' · Derivative close: ' + (marketSession.derivative_close ?? 'Unknown') : 'Exchange session not reported';
  const instruments = body.telemetry?.instruments ?? {};
  const synthetics = body.telemetry?.synthetics ?? {};
  const rows: string[] = [];
  for (const market of body.markets ?? []) {
    if (!['NSE', 'BSE'].includes(market.exchange)) continue;
    const ids = [[market.symbol, market.underlying_instrument_id], [market.symbol + '-SYN', market.synthetic_instrument_id]];
    if (market.symbol === 'NIFTY') ids.push(['NIFTY-SYN+', 'QNEXT:NIFTY-SYN+']);
    for (const [symbol, id] of ids) {
      const tick = instruments[id];
      const synthetic = synthetics[id];
      const at = tick?.last_event_time_ms ?? synthetic?.snapshot_at_ms;
      const price = tick?.price ?? synthetic?.value;
      const quality = tick?.quality ?? synthetic?.quality;
      const observed = typeof at === 'number' && at > 0;
      rows.push(`<tr><td>${storageEscape(market.exchange)}</td><td><strong>${storageEscape(symbol)}</strong></td><td>${formatPrice(price)}</td><td>${observed ? storageEscape(new Date(at).toLocaleTimeString('en-IN', {timeZone:'Asia/Kolkata'})) + ' IST' : '—'}</td><td>${storageEscape(quality ?? (observed ? 'Observed' : 'Not observed'))}</td></tr>`);
    }
  }
  target.innerHTML = rows.length ? `<div class="storage-table-wrap"><table class="storage-table"><thead><tr><th>Exchange</th><th>Symbol</th><th>Price</th><th>Last observation</th><th>Quality</th></tr></thead><tbody>${rows.join('')}</tbody></table></div>` : '<p class="muted">No enabled NSE/BSE markets reported by the runtime. Check market configuration.</p>';
}

function renderFeedStatus(response: FeedStatusResponse) {
  renderIndiaMarketStatus(response);
  const summary = document.querySelector<HTMLDivElement>('#feed-summary')!;
  const providers = document.querySelector<HTMLDivElement>('#feed-providers')!;

  if (!response.ok || !response.body) {
    summary.innerHTML = `
      <div><span>Status</span>${badge(false, 'UNAVAILABLE')}</div>
      <div><span>Reason</span><strong>${response.error ?? 'Market Core feed status unavailable'}</strong></div>
    `;
    providers.innerHTML = '';
    renderNSEMinuteUniverse();
    return;
  }

  const body = response.body;
  renderNSEMinuteUniverse(body);
  const telemetry = body.telemetry ?? { providers: {}, instruments: {} };
  const providerTelemetry = telemetry.providers ?? {};
  const resilienceProviders = body.resilience?.providers ?? {};
  const nifty = telemetry.instruments?.[body.nifty_instrument_id];
  const synthetic = telemetry.instruments?.[body.synthetic_instrument_id];
  const syntheticRuntime = telemetry.synthetic;
  const niftyState = feedState(nifty?.last_event_time_ms);
  const syntheticState = feedState(synthetic?.last_event_time_ms);
  const authority = body.resilience?.active_authorities?.[body.nifty_instrument_id]
    ?? nifty?.provider
    ?? '—';

  summary.innerHTML = `
    <div><span>NIFTY</span>${badge(niftyState.ok, niftyState.label)}<strong class="feed-price">${formatPrice(nifty?.price)}</strong></div>
    <div><span>NIFTY last tick</span><strong>${ageLabel(nifty?.last_event_time_ms)}</strong></div>
    <div><span>Authority</span><strong>${authority}</strong></div>
    <div><span>NIFTY-SYN</span>${badge(syntheticState.ok, syntheticState.label)}<strong class="feed-price">${formatPrice(synthetic?.price)}</strong></div>
    <div><span>Synthetic last tick</span><strong>${ageLabel(synthetic?.last_event_time_ms)}</strong></div>
    <div><span>ATM / legs</span><strong>${syntheticRuntime?.atm ?? '—'} / ${syntheticRuntime?.active_legs ?? '—'}</strong></div>
  `;

  const providerCard = (name: string, configured: boolean) => {
    const accepted = providerTelemetry[name];
    const raw = resilienceProviders[name];
    const lastEvent = Math.max(
      accepted?.last_event_time_ms ?? 0,
      raw?.last_event_time_ms ?? 0,
    );
    const state = configured ? feedState(lastEvent) : { ok: false, label: 'NOT CONFIGURED' };
    const received = raw?.received ?? accepted?.observed ?? 0;
    const errors = raw?.errors ?? 0;
    return `
      <div class="feed-provider-card">
        <div class="line"><strong>${name.toUpperCase()}</strong>${badge(state.ok, state.label)}</div>
        <div class="feed-kv"><span>Last event</span><strong>${configured ? ageLabel(lastEvent) : '—'}</strong></div>
        <div class="feed-kv"><span>Received</span><strong>${received}</strong></div>
        <div class="feed-kv"><span>Errors</span><strong>${errors}</strong></div>
      </div>
    `;
  };

  const gap = body.gap_recovery;
  const gapState = (gap?.failures ?? 0) > 0 && (gap?.failures ?? 0) >= (gap?.successes ?? 0)
    ? { ok: false, label: 'CHECK' }
    : { ok: true, label: (gap?.attempts ?? 0) > 0 ? 'ARMED / USED' : 'ARMED' };
  const gapCard = `
    <div class="feed-provider-card">
      <div class="line"><strong>AUTO GAP RECOVERY</strong>${badge(gapState.ok, gapState.label)}</div>
      <div class="feed-kv"><span>Attempts / success</span><strong>${gap?.attempts ?? 0} / ${gap?.successes ?? 0}</strong></div>
      <div class="feed-kv"><span>Recovered bars</span><strong>${gap?.recovered_bars ?? 0}</strong></div>
      <div class="feed-kv"><span>Exact tick replay</span><strong>${gap?.exact_tick_replay ? 'YES' : 'NO'}</strong></div>
      <div class="feed-kv"><span>Exact history TF</span><strong>${gap?.recovered_timeframes?.join(', ') || '—'}</strong></div>
      <div class="feed-kv"><span>Non-exact TF</span><strong>${gap?.non_exact_timeframes?.join(', ') || '—'}</strong></div>
      ${gap?.last_error ? `<div class="feed-kv"><span>Last error</span><strong>${gap.last_error}</strong></div>` : ''}
    </div>
  `;

  providers.innerHTML =
    providerCard('upstox', body.live_configured) +
    providerCard('dhan', body.resilience_configured) +
    gapCard;
}

async function probeBrowserStream() {
  const status = document.querySelector<HTMLSpanElement>('#browser-transport-status')!;
  status.textContent = 'Browser transport: probing WSS...';

  const url = new URL('/qnext/api/v1/stream', window.location.origin);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';

  await new Promise<void>((resolve) => {
    let settled = false;
    const socket = new WebSocket(url.toString());
    const finish = (label: string) => {
      if (settled) return;
      settled = true;
      status.textContent = `Browser transport: ${label}`;
      try { socket.close(); } catch {}
      resolve();
    };
    const timer = window.setTimeout(() => finish('REST FALLBACK'), 2500);

    socket.onmessage = (event) => {
      try {
        const message = JSON.parse(String(event.data)) as { op?: string; protocol?: string };
        if (message.op === 'hello' && message.protocol === 'QNEXT.STREAM/1') {
          window.clearTimeout(timer);
          finish('WSS READY');
        }
      } catch {
        // Ignore non-protocol frames during the short probe.
      }
    };
    socket.onerror = () => {
      window.clearTimeout(timer);
      finish('REST FALLBACK');
    };
    socket.onclose = () => {
      if (!settled) {
        window.clearTimeout(timer);
        finish('REST FALLBACK');
      }
    };
  });
}

async function loadOKXGold(): Promise<void> {
  const checkbox = document.querySelector<HTMLInputElement>('#okx-gold-enabled')!;
  const save = document.querySelector<HTMLButtonElement>('#save-okx-gold')!;
  const label = document.querySelector<HTMLElement>('#okx-gold-setting-label')!;
  const status = document.querySelector<HTMLElement>('#okx-gold-runtime-status')!;
  const last = document.querySelector<HTMLElement>('#okx-gold-last-trade')!;
  const message = document.querySelector<HTMLElement>('#okx-gold-message')!;
  checkbox.disabled = true;
  save.disabled = true;
  try {
    const state = await api.okxGold();
    checkbox.checked = state.configured;
    checkbox.disabled = !(state.supported && state.can_restart);
    save.disabled = checkbox.disabled;
    label.textContent = state.supported
      ? (state.configured ? 'CONFIGURED ON' : 'CONFIGURED OFF')
      : 'UNAVAILABLE IN DEPLOYED RELEASE';
    status.textContent = !state.supported ? 'Adapter not deployed'
      : state.restart_required ? 'Configuration change awaiting restart'
      : state.live ? 'LIVE — recent individual trades received'
      : state.running_enabled ? 'Enabled — awaiting trades or stale'
      : 'Disabled — no live OKX subscription';
    last.textContent = state.last_trade_ms
      ? `Last OKX trade: ${new Date(state.last_trade_ms).toLocaleString()} · Price: ${formatPrice(state.last_price ?? undefined)} USD`
      : 'Last OKX trade: —';
    message.textContent = state.message;
  } catch (error) {
    checkbox.disabled = true;
    save.disabled = true;
    label.textContent = 'UNAVAILABLE';
    status.textContent = 'Cannot verify installed adapter';
    last.textContent = 'Last OKX trade: —';
    message.textContent = (error as Error).message;
  }
}

async function loadOKXSwap(): Promise<void> {
  const checkbox = document.querySelector<HTMLInputElement>('#okx-swap-enabled')!;
  const save = document.querySelector<HTMLButtonElement>('#save-okx-swap')!;
  const label = document.querySelector<HTMLElement>('#okx-swap-setting-label')!;
  const status = document.querySelector<HTMLElement>('#okx-swap-runtime-status')!;
  const last = document.querySelector<HTMLElement>('#okx-swap-last-trade')!;
  const message = document.querySelector<HTMLElement>('#okx-swap-message')!;
  checkbox.disabled = true;
  save.disabled = true;
  try {
    const state = await api.okxSwap();
    checkbox.checked = state.configured;
    checkbox.disabled = !(state.supported && state.can_restart);
    save.disabled = checkbox.disabled;
    label.textContent = state.supported
      ? (state.configured ? 'CONFIGURED ON' : 'CONFIGURED OFF')
      : 'UNAVAILABLE IN DEPLOYED RELEASE';
    status.textContent = !state.supported ? 'Adapter not deployed'
      : state.restart_required ? 'Configuration change awaiting restart'
      : state.live ? 'LIVE — recent individual trades received'
      : state.running_enabled ? 'Enabled — awaiting trades or stale'
      : 'Disabled — no live OKX subscription';
    last.textContent = state.last_trade_ms
      ? `Last OKX trade: ${new Date(state.last_trade_ms).toLocaleString()} · Price: ${formatPrice(state.last_price ?? undefined)} USDT`
      : 'Last OKX trade: —';
    message.textContent = state.message;
  } catch (error) {
    checkbox.disabled = true;
    save.disabled = true;
    label.textContent = 'UNAVAILABLE';
    status.textContent = 'Cannot verify installed adapter';
    last.textContent = 'Last OKX trade: —';
    message.textContent = (error as Error).message;
  }
}

async function loadFeedStatus() {
  try {
    renderFeedStatus(await api.feedStatus());
  } catch (error) {
    renderFeedStatus({ ok: false, error: (error as Error).message });
  }
}

function renderDiagnostics(diagnostics: RuntimeDiagnostics) {
  const meta = document.querySelector<HTMLDivElement>('#diagnostics-meta')!;
  const heartbeat = diagnostics.cronHeartbeatAgeSeconds === null
    ? 'none'
    : `${diagnostics.cronHeartbeatAgeSeconds}s ago`;

  meta.innerHTML = `
    <div><span>Desired state</span><strong>${diagnostics.desiredState}</strong></div>
    <div><span>PID</span><strong>${diagnostics.pid ?? 'none'}</strong></div>
    <div><span>PID alive</span>${badge(diagnostics.pidAlive, diagnostics.pidAlive ? 'PASS' : 'NO')}</div>
    <div><span>Binary</span>${badge(diagnostics.binaryFound, diagnostics.binaryFound ? 'FOUND' : 'MISSING')}</div>
    <div><span>Cron heartbeat</span><strong>${heartbeat}</strong></div>
    <div><span>Control mode</span><strong>${diagnostics.controlMode.toUpperCase()}</strong></div>
  `;

  const log = document.querySelector<HTMLPreElement>('#diagnostics-log')!;
  log.textContent = diagnostics.logLines.length > 0
    ? diagnostics.logLines.join('\n')
    : 'No runtime log available yet.';

  log.dataset.logPath = diagnostics.logPath;
  log.dataset.binaryPath = diagnostics.binaryPath ?? '';
}

async function loadDiagnostics() {
  try {
    renderDiagnostics(await api.diagnostics());
  } catch (error) {
    const log = document.querySelector<HTMLPreElement>('#diagnostics-log')!;
    log.textContent = `Diagnostics unavailable: ${(error as Error).message}`;
  }
}

function formatStorageBytes(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return 'Unavailable';
  if (value < 1000) return `${value} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let amount = value;
  let index = -1;
  do { amount /= 1000; index++; } while (amount >= 1000 && index < units.length - 1);
  return `${amount.toFixed(1)} ${units[index]}`;
}

function storageEscape(value: string): string {
  return value.replaceAll('&', '&amp;').replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;').replaceAll('"', '&quot;').replaceAll("'", '&#39;');
}

let latestFullStorage: StorageHealthSnapshot['full_inventory'];
function renderDatedDatasets(): void {
  const target = document.getElementById('storage-dated-datasets')!;
  const full = latestFullStorage;
  if (!full?.dated_market_data) { target.textContent = 'Date breakdown unavailable until the next updated inventory.'; return; }
  const {rows, invalidRange} = filterStorageDates(full.dated_market_data.map(([date, counts]) => ({date, counts})),
    (document.getElementById('storage-days-period') as HTMLSelectElement).value,
    (document.getElementById('storage-days-from') as HTMLInputElement).value,
    (document.getElementById('storage-days-to') as HTMLInputElement).value);
  const keys = ['core', 'derived', 'raw', 'options', 'recovery', 'archive'];
  const size = (n: number) => formatStorageBytes(n);
  const partial = !full.complete || full.stale || full.dated_market_data_truncated;
  const cutoff = new Date(Date.now() - 10 * 86400000).toISOString().slice(0, 10);
  const manual = (latestStorageReceipt?.manual_actions_enabled ?? latestStorageReceipt?.actions_enabled ?? false) && !latestStorageReceipt?.manual_pending && !storageMutationPending;
  target.innerHTML = `<p class="muted">All symbols · allocated bytes · ${partial ? 'Partial or stale' : 'Fresh inventory'}. Date labels are UTC partitions, not proof of safe deletion. Unclassified/undated storage files: ${size(full.undated_storage_allocated_bytes ?? 0)}.</p>
    <p>${invalidRange ? 'Invalid date range' : `${rows.length} dates; showing up to 120. Select a narrower date range to see more.`}</p>
    <table class="storage-table"><thead><tr><th>UTC date</th><th>Core</th><th>Other candles</th><th>Raw</th><th>Options</th><th>SYN+ journal</th><th>Archives</th></tr></thead><tbody>
    ${rows.slice(0,120).map(row => `<tr><td>${storageEscape(row.date)}</td>${keys.map(key => `<td>${size(row.counts[key] ?? 0)}${manual && !partial && row.date < cutoff && (row.counts[key] ?? 0) > 0 && (key === 'raw' || key === 'options') ? ` <button type="button" class="danger compact" data-dataset-remove="${key}" data-day="${storageEscape(row.date)}">Remove</button>` : ''}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
}
function renderStorageHealth(data: StorageHealthSnapshot): void {
  const summary = document.querySelector<HTMLDivElement>('#storage-health-summary')!;
  const notes = document.querySelector<HTMLDivElement>('#storage-health-notes')!;
  const categories = document.querySelector<HTMLDivElement>('#storage-health-categories')!;
  const used = data.disk_total_bytes !== null && data.disk_free_bytes !== null
    ? data.disk_total_bytes - data.disk_free_bytes : null;
  const state = data.status === 'healthy' ? 'OK' : data.status.toUpperCase();
  const full = data.full_inventory;
  latestFullStorage = full;
  renderDatedDatasets();
  const measured = Boolean(full?.complete && !full.stale);
  const optional = full?.research_datasets?.filter(([name]) => name === 'options/1s' || name === 'options/15s').reduce((sum, [, count]) => sum + count.allocated_bytes, 0);
  document.getElementById("policy-cleanup-preview")!.textContent = measured && optional !== undefined
    ? `Optional research in local storage: ${formatStorageBytes(optional)}. This is an inventory total, not verified removable bytes.`
    : "Fresh complete cleanup inventory unavailable.";
  summary.innerHTML = `
    <div><span>QNeXT local storage</span><strong>${full ? formatStorageBytes(full.total.allocated_bytes) : 'Awaiting inventory'}</strong><small>${measured ? 'Fresh complete inventory' : 'Not certified (partial, stale or missing)'}</small></div>
    <div><span>Retention target</span><strong>30 calendar days</strong><small>See expiry status below</small></div>
    <div><span>Optional option research</span><strong>${optional === undefined ? 'Unavailable' : formatStorageBytes(optional)}</strong><small>Not authorized deletion bytes</small></div>
    <div><span>Filesystem free</span><strong>${formatStorageBytes(data.disk_free_bytes)}</strong><small>${data.disk_used_percent === null ? 'Unknown' : data.disk_used_percent.toFixed(1) + '% used'}</small></div>`;
  notes.textContent = [
    ...data.warnings,
    `Probe: ${state}; disk used ${formatStorageBytes(used)} / ${formatStorageBytes(data.disk_total_bytes)}; files scanned ${data.scanned_files}; scanned bytes ${formatStorageBytes(data.scanned_bytes)}; PHP ${data.php_can_read ? 'read' : 'no read'} / ${data.php_can_write ? 'write' : 'no write'}.`,
    'Capacity is filesystem-wide; scanned bytes are only the inspected QNeXT storage files.',
    'PHP permissions do not prove that Market Core can write.',
    data.scan_complete ? 'Directory scan complete.' : 'Directory scan incomplete: file totals are lower bounds.',
  ].join('  •  ');
  const rows = data.categories.map((c) => `<tr><td>${storageEscape(c.name)}</td><td>${c.scanned_files.toLocaleString()}</td><td>${formatStorageBytes(c.scanned_bytes)}</td><td>${c.last_modified_at ? storageEscape(new Date(c.last_modified_at).toLocaleString()) : '—'}</td></tr>`).join('');
  categories.innerHTML = `<div class="storage-table-wrap"><table class="storage-table"><thead><tr><th>Category</th><th>Files scanned</th><th>Bytes scanned</th><th>Latest change</th></tr></thead><tbody>${rows || '<tr><td colspan="4">No files observed.</td></tr>'}</tbody></table></div>`;

  if (!full) {
    categories.insertAdjacentHTML('beforeend', '<p class="muted">Complete private-root inventory is not available yet. The supervisor runs a separate scan every 15 minutes.</p>');
    return;
  }
  const label = full.complete ? 'Complete' : 'Partial';
  const inventoryRows = (items: typeof full.depth_two) => items.map(([name, count]) =>
    `<tr><td>${storageEscape(name)}</td><td>${count.files.toLocaleString()}</td><td>${formatStorageBytes(count.allocated_bytes)}</td></tr>`).join('');
  const table = (items: typeof full.depth_two) => `<div class="storage-table-wrap"><table class="storage-table"><thead><tr><th>Category</th><th>Files</th><th>Allocated disk space</th></tr></thead><tbody>${inventoryRows(items)}</tbody></table></div>`;
  categories.insertAdjacentHTML('beforeend', `
    <h3>Full QNeXT private-root inventory</h3>
    <p class="muted">${label}${full.stale ? ' · stale' : ''} · ${storageEscape(new Date(full.checked_at).toLocaleString())}. Metadata only; no deletion. Other mounts and symlinks excluded.</p>
    <p class="muted">Expired raw preview (${full.expired_raw_preview.keep_days} days): ${formatStorageBytes(full.expired_raw_preview.allocated_bytes)}</p>
    ${table(full.depth_two)}
    <h3>Research storage by dataset</h3>
    <p class="muted">SYN+ recovery journal is protected. Option snapshots are separate from live price formation.</p>
    ${full.research_datasets ? table(full.research_datasets) : '<p class="muted">Dataset breakdown available after the next updated scan.</p>'}
    <h3>Candle storage by timeframe</h3>
    <p class="muted">Derived files require source coverage and parity verification before removal.</p>
    ${table(full.market_timeframes)}
  `);

}

async function loadRawRetentionStatus(): Promise<void> {
  const target = document.querySelector<HTMLDivElement>('#storage-raw-retention')!;
  try {
    const response = await api.feedStatus();
    const activeRecording = document.getElementById('active-option-recording');
    if (activeRecording) activeRecording.textContent = response.ok && response.body?.option_recording ? response.body.option_recording.toUpperCase() : 'Not reported';
    const raw = response.ok ? response.body?.raw_capture_configured : undefined;
    document.getElementById("active-raw-capture")!.textContent = raw === undefined ? "Not reported" : raw ? "ON" : "OFF";
    const state = response.body?.raw_retention;
    if (!response.ok || !state) {
      target.textContent = 'Raw capture retention status is unavailable while Market Core is offline.';
      return;
    }
    if (!state.enabled) {
      target.textContent = 'Raw capture automatic cleanup: disabled by runtime configuration.';
      return;
    }
    const lastRun = state.last_run_at ? new Date(state.last_run_at).toLocaleString() : 'Not yet run';
    const last = state.last_result;
    const held = state.mode === 'verification_required';
    const summary = last
      ? held ? `${last.eligible_files ?? 0} age-eligible files (${formatStorageBytes(last.eligible_bytes ?? 0)}) held for verification.` : `Last pass: ${last.deleted_files} removed; ${formatStorageBytes(last.reclaimed_bytes)} reclaimed; ${last.scanned_files} files checked.`
      : 'No completed sweep yet.';
    target.textContent = `Raw capture retention: ${state.keep_days} UTC calendar days (${held ? 'verification hold; hourly scan only' : 'automatic hourly sweep'}). Last run: ${lastRun}. ${summary}${last?.incomplete ? ' Bounded scan; candidate totals may be partial.' : ''}${state.last_error ? ' Error: ' + state.last_error : ''}`;
  } catch (error) {
    target.textContent = `Raw cleanup status unavailable: ${(error as Error).message}`;
    document.getElementById('active-option-recording')!.textContent = 'Not reported';
    document.getElementById('active-raw-capture')!.textContent = 'Not reported';
  }
}

async function loadStorageHealth(): Promise<void> {
  void loadRawRetentionStatus();
  try {
    renderStorageHealth(await api.storageHealth());
  } catch (error) {
    latestFullStorage = undefined;
    renderDatedDatasets();
    document.querySelector<HTMLDivElement>('#storage-health-summary')!.textContent = `Storage monitoring unavailable: ${(error as Error).message}`;
  }
}

document.querySelector('#refresh-storage')!.addEventListener('click', () => {
  void loadStorageReceipt();
  void loadStorageHealth();
  void loadStoragePolicy();
  if (document.querySelector<HTMLDetailsElement>('#storage-candle-details')) {
    void loadStorageDays(document.querySelector<HTMLSelectElement>('#storage-symbol-select')?.value || undefined);
  }
});

const policyRaw = document.querySelector<HTMLSelectElement>('#policy-raw')!;
const policyCapture = document.querySelector<HTMLSelectElement>('#policy-capture')!;
const policySampling = document.querySelector<HTMLSelectElement>('#policy-sampling')!;
const policyArchive = document.querySelector<HTMLInputElement>('#policy-archive')!;
const policyArchiveDays = document.querySelector<HTMLSelectElement>('#policy-archive-days')!;
const policyRetire = document.querySelector<HTMLInputElement>('#policy-retire')!;
const policyLogs = document.querySelector<HTMLInputElement>('#policy-logs')!;
const policyLogExpiry = document.querySelector<HTMLInputElement>('#policy-log-expiry')!;
const policyLogDays = document.querySelector<HTMLSelectElement>('#policy-log-days')!;
const policyLabRetention = document.querySelector<HTMLSelectElement>('#policy-lab-retention')!;
const policyQuantRetention = document.querySelector<HTMLSelectElement>('#policy-quant-retention')!;
const policyWarning = document.querySelector<HTMLInputElement>('#policy-warning')!;
const policyCritical = document.querySelector<HTMLInputElement>('#policy-critical')!;
const policySave = document.querySelector<HTMLButtonElement>('#policy-save')!;
const policyOutput = document.querySelector<HTMLPreElement>('#policy-output')!;
type SavedStoragePolicy = Awaited<ReturnType<typeof api.storagePolicy>>;
let savedPolicy: SavedStoragePolicy | null = null;
let policyBusy = false;
const policyLean = document.querySelector<HTMLButtonElement>('#policy-lean')!;
const policyStop = document.querySelector<HTMLButtonElement>('#policy-stop-recording')!;
const policyRestart = document.querySelector<HTMLButtonElement>('#policy-restart')!;
const policyReclaim = document.querySelector<HTMLButtonElement>('#policy-reclaim')!;
const policyVerify = document.querySelector<HTMLButtonElement>('#policy-verify')!;
const policyCancel = document.querySelector<HTMLButtonElement>('#policy-cancel-clean')!;
const policyMessage = document.querySelector<HTMLElement>('#policy-message')!;
const policyRefresh = document.querySelector<HTMLButtonElement>('#policy-refresh')!;
const policyDetails = document.querySelector<HTMLDetailsElement>('#storage-policy-details')!;
function updatePolicyButtons(): void {
  const unavailable = policyBusy || !savedPolicy;
  policySave.disabled = unavailable;
  policyLean.disabled = unavailable || (savedPolicy?.policy.chart_cleanup !== undefined && savedPolicy.policy.chart_cleanup !== 'off');
  const recordingOff = savedPolicy?.policy.option_sampling === 'off' && savedPolicy?.policy.raw_capture === 'off';
  policyStop.disabled = unavailable || recordingOff;
  policyStop.textContent = recordingOff ? 'Recording OFF saved' : 'Stop optional recording';
  policyRestart.disabled = unavailable || (savedPolicy?.policy.chart_cleanup !== undefined && savedPolicy.policy.chart_cleanup !== 'off');
  policyRefresh.disabled = policyBusy;
  const job = savedPolicy?.maintenance.chart_cleanup as Record<string, unknown> | undefined;
  const mode = savedPolicy?.policy.chart_cleanup ?? 'off';
  const verified = mode === 'verify' && job?.mode === 'verify' && job?.run === savedPolicy?.policy.chart_cleanup_run && job?.state === 'COMPLETE' && Number(job?.verified) > 0;
  policyVerify.disabled = unavailable || mode !== 'off';
  policyCancel.disabled = unavailable || mode === 'off';
  policyCancel.textContent = job?.state === 'COMPLETE' && mode !== 'verify' ? 'Finish cleanup' : 'Cancel cleanup';
  policyReclaim.disabled = unavailable || !savedPolicy?.actions_enabled || !verified;
  policyReclaim.textContent = !savedPolicy ? 'Checking cleanup…' : !savedPolicy.actions_enabled ? 'Cleanup locked on host' : 'Clean unnecessary research';
  policyDetails.querySelectorAll<HTMLInputElement | HTMLSelectElement>('input, select').forEach(input => { input.disabled = unavailable || mode !== 'off'; });
  if (mode !== 'off') policySave.disabled = true;
}
function applyStoragePolicyResponse(response: SavedStoragePolicy): void {
  savedPolicy = response;
  const p = response.policy;
  policyRaw.value = p.raw_days === null ? 'inherit' : String(p.raw_days);
  policyCapture.value = p.raw_capture ?? 'inherit';
  policySampling.value = p.option_sampling;
  policyArchive.checked = p.archive_enabled;
  document.querySelector<HTMLInputElement>('#policy-daily-recycle')!.checked = p.online_recycle_daily === true;
  policyArchiveDays.value = String(p.archive_after_days);
  policyRetire.checked = p.research_auto_retire;
  policyLogs.checked = p.log_rotation_enabled;
  policyLogExpiry.checked = p.log_expiry_enabled;
  policyLogDays.value = String(p.log_keep_days);
  policyLabRetention.value = p.lab_quarantine_days === null ? 'off' : String(p.lab_quarantine_days);
  policyQuantRetention.value = p.quant_quarantine_days === null ? 'off' : String(p.quant_quarantine_days);
  policyWarning.value = String(p.warning_percent);
  policyCritical.value = String(p.critical_percent);
  document.getElementById('policy-recording-state')!.textContent = 'Saved option recording: ' + p.option_sampling.toUpperCase()
    + '. Raw capture: ' + (p.raw_capture ?? 'inherit').toUpperCase() + '. Raw retention: ' + (p.raw_days === null ? 'runtime default' : p.raw_days === 0 ? 'no automatic expiry' : p.raw_days + ' days')
    + '. Restart required after policy changes; saved configuration is not proof of active runtime settings.';
  const maintenance = response.maintenance;
  const expiry = maintenance.candle_retirement as Record<string, unknown> | undefined;
  document.getElementById('candle-expiry-state')!.textContent =
    p.online_recycle_daily === true ? 'Automatic daily 30-day recycle enabled. Live writer and lock checks apply; see Recycle status.' : maintenance.candle_expiry_configured === true
      ? '30-day expiry configured; runtime restart and stopped maintenance window required. Latest: ' + String(expiry?.state ?? 'NOT_RUN') + '. Reclaimed last pass: ' + formatStorageBytes(Number(expiry?.reclaimed_bytes ?? 0))
      : 'Daily automatic recycle is OFF. Manual expired-history Recycle remains available.';
  const retirement = maintenance.research_retirement as Record<string, unknown> | undefined;
  const research = maintenance.research as Record<string, unknown> | undefined;
  const job = maintenance.chart_cleanup as Record<string, unknown> | undefined;
  const mode = p.chart_cleanup ?? 'off';
  const current = job?.run === p.chart_cleanup_run && job?.mode === mode;
  const report = current || mode === 'off' ? job : undefined;
  document.getElementById('policy-verification')!.textContent = mode === 'off' ? 'Click Stop & verify candles to check historical coverage.' : !report ? 'Queued. Wait for the stopped maintenance worker; refresh status.' : `${report.state}: ${report.scanned ?? 0} checked, ${report.verified ?? 0} verified, ${report.held ?? 0} held. Verified source: ${formatStorageBytes(Number(report.verified_bytes ?? 0))}. ${report.last ?? ''}`;
  document.getElementById('policy-cleanup-result')!.textContent = report && (report.mode === 'local' || report.mode === 'external') ? `Net archive conversion savings: ${formatStorageBytes(Number(report.reclaimed_bytes ?? 0))}. Filesystem free: ${formatStorageBytes(Number(report.before_free_bytes))} → ${formatStorageBytes(Number(report.after_free_bytes ?? report.before_free_bytes))}. ${report.state}` : 'No cleanup completed for this run.';
  const reason = !response.actions_enabled ? 'Cleanup locked on host. Enable QNEXT_STORAGE_ACTIONS_ENABLED after verification; recording OFF does not delete existing files.'
    : maintenance.research_backup_ready !== true ? 'Blocked: configure a separate mounted research backup on the host, then verify restore and dependent readers.'
    : p.research_auto_retire ? maintenance.research_post_close_certified === true && p.option_sampling === 'off' ? 'Cleanup enabled: after 17:00 IST, subject to active recording OFF and verified backups.' : 'Cleanup enabled: requires stopped window until after-close certification and recording OFF.'
    : 'Backup mount detected. Verify backup/restore and readers before enabling cleanup. After-close mode requires host certification.';
  const stateText = [research, retirement].filter(Boolean).map(report => {
    const state = String(report?.state ?? 'NOT_RUN').replaceAll('_', ' ');
    const detail = report?.error ? ': ' + String(report.error) : '';
    return state + detail;
  }).join(' · ');
  const reclaimed = retirement?.state === 'RETIRED_WITH_VERIFIED_BACKUP' && typeof retirement.reclaimed_bytes === 'number'
    ? ' Last verified retirement reclaimed ' + formatStorageBytes(retirement.reclaimed_bytes) + '.' : '';
  document.getElementById('policy-cleanup-state')!.textContent = mode === 'off' ? reason + (stateText ? ' Latest worker reports: ' + stateText + '.' : '') + reclaimed : !response.actions_enabled ? reason : 'Verified days only. Keep QNeXT stopped during cleanup; refresh status, then restart to resume feeds.';
  policyOutput.textContent = JSON.stringify(maintenance, null, 2);
  updatePolicyButtons();
}
async function loadStoragePolicy(): Promise<void> {
  if (policyBusy) return;
  policyBusy = true;
  updatePolicyButtons();
  try {
    applyStoragePolicyResponse(await api.storagePolicy());
  } catch (error) {
    savedPolicy = null;
    policyMessage.textContent = 'Cannot load policy: ' + (error as Error).message;
  } finally {
    policyBusy = false;
    updatePolicyButtons();
  }
}
async function savePolicy(p: SavedStoragePolicy['policy'], message: string): Promise<boolean> {
  if (policyBusy || !savedPolicy?.version) {
    policyMessage.textContent = 'Reload the current storage policy before saving.';
    return false;
  }
  policyBusy = true;
  updatePolicyButtons();
  try {
    const response = await api.saveStoragePolicy({ ...p, expected_version: savedPolicy.version, confirm: 'APPLY STORAGE POLICY' });
    applyStoragePolicyResponse(response);
    policyMessage.textContent = message;
    return true;
  } catch (error) {
    savedPolicy = null;
    policyMessage.textContent = 'Policy not confirmed saved: ' + (error as Error).message + '. Reload before retrying.';
    return false;
  } finally {
    policyBusy = false;
    updatePolicyButtons();
  }
}
policyStop.addEventListener('click', () => {
  if (!savedPolicy || policyBusy) return;
  if (!window.confirm('Stop optional raw and option recording after restart? Existing files, live option processing and SYN+ recovery are preserved. Unsaved advanced settings are not applied.')) return;
  void savePolicy({ ...savedPolicy.policy, option_sampling: 'off', raw_capture: 'off' }, 'Recording OFF saved. Use Restart to activate; existing files are unchanged.');
});
policyLean.addEventListener('click', () => {
  if (!savedPolicy || policyBusy) return;
  const enabled = savedPolicy.actions_enabled;
  const description = enabled ? 'Stop raw and option recording, and expire verified closed-log archives after 7 days. Raw files remain held for verification.' : 'Cleanup is locked; only stop optional raw and option recording.';
  if (!window.confirm(description + ' Preserve canonical candles, recovery journals and existing retirement policy. Unsaved advanced settings are not applied. Save this policy?')) return;
  const p = { ...savedPolicy.policy, option_sampling: 'off' as const, raw_capture: 'off' as const };
  if (enabled) Object.assign(p, { log_keep_days: 7, log_rotation_enabled: true, log_expiry_enabled: true });
  void savePolicy(p, 'Lean Mode saved. Restart to activate runtime changes. ' + (enabled ? 'Cleanup runs according to worker policy.' : 'Host cleanup remains locked.'));
});
policyVerify.addEventListener('click', async () => {
  if (!savedPolicy || policyBusy || !window.confirm('Stop market feeds and optional recording, then verify closed historical candles? Keep services stopped until cleanup finishes.')) return;
  const run = String(Date.now());
  const saved = await savePolicy({ ...savedPolicy.policy, option_sampling: 'off', raw_capture: 'off', research_auto_retire: false, chart_cleanup: 'verify', chart_cleanup_run: run }, 'Verification requested.');
  if (saved && savedPolicy?.policy.chart_cleanup === 'verify' && savedPolicy.policy.chart_cleanup_run === run) {
    try { await api.service('stop'); } catch (error) { policyMessage.textContent = 'Stop failed: ' + (error as Error).message; }
  }
});
policyReclaim.addEventListener('click', () => {
  if (!savedPolicy || policyBusy || policyReclaim.disabled) return;
  const external = savedPolicy.maintenance.research_backup_ready === true;
  if (!window.confirm((external ? 'Archive verified option research to separate backup.' : 'Losslessly compress verified option research on the same disk (not an independent backup).') + ' Original JSONL is removed only after byte verification. Historical option research requires archive restoration; confirm dependent readers are stopped and restore is verified. Keep QNeXT stopped. Proceed?')) return;
  void savePolicy({ ...savedPolicy.policy, chart_cleanup: external ? 'external' : 'local' }, 'Cleanup queued. Refresh status for actual results.');
});
policyCancel.addEventListener('click', () => {
  if (!savedPolicy || policyBusy) return;
  void savePolicy({ ...savedPolicy.policy, chart_cleanup: 'off', chart_cleanup_run: '' }, 'Cleanup closed. Previously verified archives remain; use Restart to resume feeds.');
});
policyRestart.addEventListener('click', async () => {
  if (!savedPolicy || policyBusy || !window.confirm('Restart QNeXT now to load saved recording and retention policy? This briefly interrupts live market feeds.')) return;
  policyBusy = true;
  updatePolicyButtons();
  try {
    const result = await api.service('restart');
    policyMessage.textContent = result.ok ? 'Restart requested. Verify service and chart status after reconnect.' : 'Restart not confirmed: ' + result.output;
  } catch (error) {
    policyMessage.textContent = 'Restart not confirmed: ' + (error as Error).message;
  } finally {
    policyBusy = false;
    updatePolicyButtons();
  }
});
policySave.addEventListener('click', () => {
  if (!savedPolicy || policyBusy) return;
  const raw = policyRaw.value === 'inherit' ? null : Number(policyRaw.value);
  const labDays = policyLabRetention.value === 'off' ? null : Number(policyLabRetention.value);
  const quantDays = policyQuantRetention.value === 'off' ? null : Number(policyQuantRetention.value);
  if ((raw !== null || policyLogExpiry.checked || policyRetire.checked || labDays !== null || quantDays !== null) && !savedPolicy.actions_enabled) {
    policyMessage.textContent = 'Retention changes are locked by the host.';
    return;
  }
  if (policyRetire.checked && savedPolicy.maintenance.research_backup_ready !== true) {
    policyMessage.textContent = 'Research retirement blocked: separate mounted backup not detected.';
    return;
  }
  const daily = document.querySelector<HTMLInputElement>('#policy-daily-recycle')!.checked;
  if (window.prompt('Review storage settings. Daily Recycle, if enabled, permanently deletes expired candles, journals and optional captures every UTC day, retaining Keep pins and overlapping calendar periods. Other runtime settings may require restart. Type APPLY STORAGE POLICY.') !== 'APPLY STORAGE POLICY') return;
  void savePolicy({
    schema: 'QNEXT.STORAGE.POLICY/1', online_recycle_daily: daily, raw_days: raw, raw_capture: policyCapture.value as 'inherit' | 'off' | 'on',
    option_sampling: policySampling.value as 'inherit' | '1s+15s' | '15s' | 'off',
    archive_enabled: policyArchive.checked, archive_after_days: Number(policyArchiveDays.value),
    research_auto_retire: policyRetire.checked, chart_cleanup: savedPolicy.policy.chart_cleanup, chart_cleanup_run: savedPolicy.policy.chart_cleanup_run, log_rotation_enabled: policyLogs.checked,
    log_expiry_enabled: policyLogExpiry.checked, log_keep_days: Number(policyLogDays.value),
    lab_quarantine_days: labDays, quant_quarantine_days: quantDays,
    warning_percent: Number(policyWarning.value), critical_percent: Number(policyCritical.value),
  }, 'Storage policy saved. Restart for runtime changes.');
});
policyRefresh.addEventListener('click', () => {
  if (policyBusy) return;
  void loadStoragePolicy();
  void loadStorageHealth();
});

const cleanupScope = document.querySelector<HTMLSelectElement>('#intelligence-cleanup-scope')!;
const cleanupExperiment = document.querySelector<HTMLInputElement>('#intelligence-cleanup-experiment')!;
const cleanupBatch = document.querySelector<HTMLInputElement>('#intelligence-cleanup-batch')!;
const cleanupOutput = document.querySelector<HTMLPreElement>('#intelligence-cleanup-output')!;
const cleanupReset = document.querySelector<HTMLButtonElement>('#intelligence-cleanup-reset')!;
let cleanupPreview: { scope: 'quant' | 'lab'; experimentId: string; token: string } | null = null;
let cleanupRequest: { scope: 'quant' | 'lab'; id: string; operation: string; experimentId: string } | null = null;
const selectedCleanupScope = (): 'quant' | 'lab' => cleanupScope.value === 'lab' ? 'lab' : 'quant';
let cleanupPolling = false;
let cleanupSubmitting = false;
let cleanupReadGeneration = 0;
function cleanupVisible(): boolean {
  return document.visibilityState === 'visible' && document.body.dataset.opsView === 'storage';
}
function cleanupSelectionChanged(): void {
  cleanupReadGeneration++;
  clearCleanupPreview();
}
async function loadCleanupExperiments(): Promise<void> {
  if (selectedCleanupScope() !== 'lab') return;
  try {
    const status = await api.intelligenceCleanupStatus('lab');
    if (selectedCleanupScope() !== 'lab') return;
    const options = document.querySelector<HTMLDataListElement>('#cleanup-experiment-options')!;
    options.replaceChildren(...(status.experiments ?? []).map(experiment => {
      const option = document.createElement('option');
      option.value = experiment.experiment_id;
      option.label = experiment.lifecycle_state;
      return option;
    }));
  } catch (error) {
    cleanupOutput.textContent = 'Experiment list unavailable: ' + (error as Error).message;
  }
}
function clearCleanupPreview(): void {
  cleanupPreview = null;
  cleanupReset.disabled = true;
}
cleanupScope.addEventListener('change', () => { cleanupSelectionChanged(); void loadCleanupExperiments(); });
cleanupExperiment.addEventListener('input', cleanupSelectionChanged);
async function queueIntelligenceCleanup(operation: string): Promise<void> {
  if (cleanupSubmitting || cleanupPolling) return;
  const scope = selectedCleanupScope();
  const experimentId = scope === 'lab' ? cleanupExperiment.value.trim() : '';
  const payload: Record<string, unknown> = { operation, experimentId };
  if (operation === 'quarantine') {
    if (!cleanupPreview || cleanupPreview.scope !== scope || cleanupPreview.experimentId !== experimentId) return;
    if (window.prompt('Stop QNeXT and external intelligence jobs. Type RESET INTELLIGENCE DATA to quarantine the previewed records.') !== 'RESET INTELLIGENCE DATA') return;
    payload.previewToken = cleanupPreview.token;
    payload.confirm = 'RESET INTELLIGENCE DATA';
  } else if (operation === 'restore') {
    if (window.prompt('Stop QNeXT and external intelligence jobs. Type RESTORE INTELLIGENCE DATA to restore the batch.') !== 'RESTORE INTELLIGENCE DATA') return;
    payload.batchId = cleanupBatch.value.trim();
    payload.confirm = 'RESTORE INTELLIGENCE DATA';
  }
  if (operation === 'purge') {
    const batchId = cleanupBatch.value.trim();
    if (!/^[0-9a-f]{32}$/.test(batchId)) { cleanupOutput.textContent = 'Choose a valid quarantine batch before permanent deletion.'; return; }
    if (window.prompt('Permanently delete quarantine batch ' + batchId + '? Verify an external backup and stop all writers first. Type PURGE BACKED UP INTELLIGENCE DATA.') !== 'PURGE BACKED UP INTELLIGENCE DATA') return;
    payload.batchId = batchId;
    payload.confirm = 'PURGE BACKED UP INTELLIGENCE DATA';
  }
  clearCleanupPreview();
  cleanupSubmitting = true;
  try {
    const queued = await api.intelligenceCleanup(scope, payload);
    cleanupRequest = { scope, id: queued.requestId, operation, experimentId };
    cleanupOutput.textContent = 'Queued: ' + queued.requestId + '. Checking automatically while Data Manager is open.';
    void pollCleanupRequest(queued.requestId);
  } catch (error) {
    cleanupOutput.textContent = (error as Error).message;
  } finally {
    cleanupSubmitting = false;
  }
}
async function pollCleanupRequest(id: string): Promise<void> {
  cleanupPolling = true;
  try {
    // Bound browser polling and never infer successful deletion from a queued request.
    for (let attempt = 0; attempt < 30; attempt++) {
      await new Promise<void>(resolve => window.setTimeout(resolve, 2000));
      if (!cleanupVisible() || cleanupRequest?.id !== id || cleanupRequest.scope !== selectedCleanupScope()) return;
      if (await checkIntelligenceCleanup()) return;
    }
    cleanupOutput.textContent += '\nStill pending or result unavailable. Use Check result; do not submit the operation again blindly.';
  } finally {
    cleanupPolling = false;
  }
}
async function checkIntelligenceCleanup(): Promise<boolean> {
  const scope = selectedCleanupScope();
  const generation = ++cleanupReadGeneration;
  try {
    const status = await api.intelligenceCleanupStatus(scope);
    if (generation !== cleanupReadGeneration || scope !== selectedCleanupScope()) return false;
    const op = status.operation;
    const result = op?.result;
    const experiments = status.experiments?.map(e => e.experiment_id + ' — ' + e.lifecycle_state).join('\n') ?? '';
    cleanupOutput.textContent = (op?.action === 'cleanup' ? JSON.stringify(op, null, 2) : 'No current cleanup result.') + (experiments ? '\nLab experiments:\n' + experiments : '');
    clearCleanupPreview();
    if (op?.action === 'cleanup' && op.state === 'SUCCESS' && cleanupRequest?.scope === scope && cleanupRequest.id === op.request_id && cleanupRequest.operation === 'preview' && typeof result?.preview_token === 'string' && Array.isArray(result.targets) && result.targets.length > 0) {
      cleanupPreview = { scope, experimentId: cleanupRequest.experimentId, token: result.preview_token };
      cleanupReset.disabled = false;
    }
    const matched = op?.action === 'cleanup' && cleanupRequest?.scope === scope && cleanupRequest.id === op.request_id;
    if (matched && op?.state === 'SUCCESS' && typeof result?.batch_id === 'string') cleanupBatch.value = result.batch_id;
    if (matched && op?.state === 'SUCCESS' && cleanupRequest?.operation === 'purge') {
      void loadStorageHealth();
    }
    return Boolean(matched && (op?.state === 'SUCCESS' || op?.state === 'FAILED' || op?.state === 'ERROR'));
  } catch (error) {
    if (generation === cleanupReadGeneration) {
      cleanupOutput.textContent = (error as Error).message;
      clearCleanupPreview();
    }
    return false;
  }
}
document.querySelector('#intelligence-cleanup-preview')!.addEventListener('click', () => void queueIntelligenceCleanup('preview'));
document.querySelector('#intelligence-cleanup-status')!.addEventListener('click', () => void checkIntelligenceCleanup());
cleanupReset.addEventListener('click', () => void queueIntelligenceCleanup('quarantine'));
document.querySelector('#intelligence-cleanup-restore')!.addEventListener('click', () => void queueIntelligenceCleanup('restore'));
document.querySelector('#intelligence-cleanup-purge')!.addEventListener('click', () => void queueIntelligenceCleanup('purge'));

let latestStorageInventory: StorageDayInventory | null = null;
let storageReadGeneration = 0;
let storageMutationPending = false;

type StorageReceipt = Awaited<ReturnType<typeof api.storageOperation>>;
let latestStorageReceipt: StorageReceipt | undefined;
let receiptGeneration = 0;

function renderStorageReceipt(data: StorageReceipt): void {
  latestStorageReceipt = data;
  const manual = data.manual_actions_enabled ?? data.actions_enabled;
  const report = data.manual_remove;
  const recycle = document.querySelector<HTMLButtonElement>('#recycle-storage')!;
  const upgradeRecycle = report?.scope === 'recycle' && ['WAITING_FOR_STOP', 'WAITING_FOR_WRITERS', 'RECONFIRM_REQUIRED'].includes(report.state);
  recycle.disabled = !manual || storageMutationPending || (!upgradeRecycle && (data.manual_pending ?? (report?.state === 'QUEUED' || report?.state === 'RUNNING')));
  const recycleStatus = document.getElementById('recycle-storage-status')!;
  const dispatch = data.recycle_dispatch;
  const isRecycle = report?.scope === 'recycle';
  const state = isRecycle ? report.state : 'READY';
  const cutoff = new Date(Date.now() - 29 * 86400000).toISOString().slice(0, 10);
  const labels: Record<string, string> = {READY: 'Ready', QUEUED: 'Queued', RUNNING: 'Deleting', WAITING_FOR_STOP: 'Retry available', WAITING_FOR_WRITERS: 'Writer check', RECONFIRM_REQUIRED: 'Confirm again', COMPLETED: 'Completed', COMPLETED_WITH_HELD: 'Completed with held files', FAILED: 'Needs attention'};
  document.getElementById('recycle-state')!.textContent = labels[state] ?? state;
  document.getElementById('recycle-files')!.textContent = String(isRecycle ? report.deleted_files ?? 0 : 0);
  document.getElementById('recycle-bytes')!.textContent = formatStorageBytes(isRecycle ? report.reclaimed_bytes ?? 0 : 0);
  document.getElementById('recycle-cutoff')!.textContent = isRecycle ? report.date : cutoff;
  const heartbeat = dispatch?.heartbeat_age_seconds;
  document.getElementById('recycle-worker')!.textContent = heartbeat == null ? 'Not observed' : heartbeat > 180 ? 'Stale heartbeat' : 'Active';
  const dispatchLabels: Record<string, string> = {NOT_OBSERVED: 'New worker dispatch not yet observed. Check active supervisor release.', WORKER_MISSING: 'Cleanup worker missing from active release.', RUNTIME_UNAVAILABLE: 'Managed runtime unavailable.', BINARY_MISMATCH: 'Running binary differs from deployed release.', WORKER_ERROR: 'Worker exited unsuccessfully; inspect runtime diagnostics.', RUNNING: 'Worker executing.', DISPATCHED: 'Worker invoked successfully; see cleanup result.'};
  document.getElementById('recycle-dispatch-status')!.textContent = (dispatchLabels[dispatch?.state ?? 'NOT_OBSERVED'] ?? '') + (dispatch?.checked_at ? ' Last dispatch: ' + dispatch.checked_at : '') + (isRecycle && report.checked_at ? ' Last job check: ' + report.checked_at : '');
  recycle.textContent = upgradeRecycle ? 'Retry / confirm cleanup' : 'Recycle expired history';
  recycleStatus.textContent = !isRecycle ? 'Delete expired history online. Keep pins, overlapping calendar periods and backups remain protected.' : state === 'WAITING_FOR_STOP' || state === 'RECONFIRM_REQUIRED' ? 'Previous request is waiting under the old cleanup flow. Confirm again to retry online.' : (report.error || (state === 'COMPLETED' ? 'Eligible files removed. Check fresh disk usage above.' : 'Cleanup is bounded; see counters and last job check.')) + (data.manual_pending === false && ['QUEUED', 'RUNNING', 'WAITING_FOR_WRITERS'].includes(state) ? ' Request expired; confirm again.' : '');
  recycle.title = !manual ? 'Manual cleanup is disabled by the host' : storageMutationPending ? 'Submitting cleanup request' : recycle.disabled ? 'Another removal request is pending' : '';
}

async function loadStorageReceipt(): Promise<void> {
  const generation = ++receiptGeneration;
  try {
    const receipt = await api.storageOperation();
    if (generation === receiptGeneration) { renderStorageReceipt(receipt); renderDatedDatasets(); }
  } catch (error) {
    if (generation !== receiptGeneration) return;
    latestStorageReceipt = undefined;
    renderDatedDatasets();
    document.querySelector<HTMLButtonElement>('#recycle-storage')!.disabled = true;
    document.getElementById('recycle-storage-status')!.textContent = 'Cleanup status unavailable: ' + (error as Error).message;
  }
}

function renderStorageDays(data: StorageDayInventory): void {
  latestStorageInventory = data;
  renderDatedDatasets();
  const manual = data.manual_actions_enabled ?? data.actions_enabled;
  const picker = document.querySelector<HTMLSelectElement>('#storage-symbol-select')!;
  const previous = picker.value;
  picker.innerHTML = data.symbols.map((name) => `<option value="${storageEscape(name)}">${storageEscape(name)}</option>`).join('');
  picker.value = data.symbol ?? previous;
  const notes = document.querySelector<HTMLDivElement>('#storage-days-notes')!;
  notes.textContent = `${data.notice} Manual removal: older than ${data.manual_remove_min_age_days ?? 10} UTC days. ${manual ? 'Manual removal enabled. Expired candles can be removed online.' : 'Manual removal explicitly disabled by host.'} ${data.complete ? '' : 'Inventory scan is partial; do not assume missing dates are absent.'}`;
  const period = document.querySelector<HTMLSelectElement>('#storage-days-period')!.value;
  const from = document.querySelector<HTMLInputElement>('#storage-days-from')!;
  const to = document.querySelector<HTMLInputElement>('#storage-days-to')!;
  from.disabled = to.disabled = period !== 'custom';
  const { rows: visibleDays, invalidRange } = filterStorageDates(data.days, period, from.value, to.value);
  const selection = document.querySelector<HTMLElement>('#storage-days-selection')!;
  selection.textContent = invalidRange ? 'From date must not be later than To date.' :
    `${visibleDays.length} of ${data.days.length} returned dates · ${formatStorageBytes(visibleDays.reduce((sum, day) => sum + day.bytes, 0))} apparent file size (not reclaimable bytes).${data.complete ? '' : ' Partial inventory.'}`;
  const report = data.manual_remove;
  const cutoff = new Date(Date.now() - 29 * 86400000).toISOString().slice(0, 10);
  if (report && report.scope !== 'recycle') notes.textContent += ` Last manual removal: ${report.symbol} / ${report.date} — ${report.state}; removed allocated bytes: ${formatStorageBytes(report.reclaimed_bytes ?? 0)}.${report.error ? ' ' + report.error : ''}`;
  const body = visibleDays.map((day) => {
    const state = day.state === 'quarantined' ? 'Quarantined'
      : day.state === 'mixed' ? 'Mixed — review'
      : day.kept ? 'Kept' : day.date < cutoff ? 'Expired' : day.protected ? 'Retained' : 'Eligible';
    const toggle = day.state === 'active' || day.state === 'quarantined'
      ? `<button type="button" class="secondary compact" data-storage-action="keep" data-day="${day.date}" data-keep="${day.kept ? 'false' : 'true'}">${day.kept ? 'Unkeep' : 'Keep'}</button>`
      : '';
    const move = day.state === 'quarantined' && data.actions_enabled
      ? `<button type="button" class="secondary compact" data-storage-action="restore" data-day="${day.date}">Restore</button>`
      : day.removal_eligible && data.actions_enabled ? `<button type="button" class="danger compact" data-storage-action="quarantine" data-day="${day.date}">Quarantine</button>` : '';
    const remove = day.manual_remove_eligible ? `<button type="button" class="danger compact" data-storage-action="remove" data-day="${day.date}" ${manual ? '' : 'disabled title="Manual removal disabled by host"'}>Remove</button>` : '';
    return `<tr>
      <td>${storageEscape(day.date)}</td><td>${storageEscape(day.timeframes.join(', '))}</td>
      <td>${day.files.toLocaleString()}</td><td>${formatStorageBytes(day.bytes)}</td>
      <td>${storageEscape(state)}</td><td><div class="storage-day-actions">${toggle}${remove}${move}</div></td>
    </tr>`;
  }).join('');
  document.querySelector<HTMLDivElement>('#storage-days-list')!.innerHTML =
    `<table class="storage-table"><thead><tr><th>UTC day</th><th>Timeframes</th><th>Files</th><th>Size</th><th>Retention state</th><th>Actions</th></tr></thead><tbody>${body || '<tr><td colspan="6">No returned history dates match this selection.</td></tr>'}</tbody></table>`;
}

async function loadStorageDays(symbol?: string): Promise<void> {
  const generation = ++storageReadGeneration;
  latestStorageInventory = null;
  document.querySelector<HTMLElement>('#storage-days-selection')!.textContent = '';
  document.querySelector<HTMLDivElement>('#storage-days-list')!.textContent = 'Loading selected symbol…';
  try {
    const data = await api.storageDays(symbol);
    if (generation === storageReadGeneration) {
      renderStorageDays(data);
      // Inventory is not the authority for command permission or job state.
    }
  } catch (error) {
    if (generation !== storageReadGeneration) return;
    document.querySelector<HTMLDivElement>('#storage-days-notes')!.textContent =
      `Day inventory unavailable: ${(error as Error).message}`;
    document.querySelector<HTMLDivElement>('#storage-days-list')!.textContent = 'No inventory available.';
  }
}

for (const id of ['storage-days-period', 'storage-days-from', 'storage-days-to']) {
  document.getElementById(id)!.addEventListener('change', () => {
    const custom = document.querySelector<HTMLSelectElement>('#storage-days-period')!.value === 'custom';
    document.querySelector<HTMLInputElement>('#storage-days-from')!.disabled = !custom;
    document.querySelector<HTMLInputElement>('#storage-days-to')!.disabled = !custom;
    renderDatedDatasets();
    if (latestStorageInventory) renderStorageDays(latestStorageInventory);
  });
}
document.querySelector<HTMLSelectElement>('#storage-symbol-select')!.addEventListener('change', (event) => {
  void loadStorageDays((event.currentTarget as HTMLSelectElement).value);
});

document.querySelector('#recycle-storage')!.addEventListener('click', async () => {
  if (storageMutationPending || !latestStorageReceipt) return;
  const cutoff = new Date(Date.now() - 29 * 86400000).toISOString().slice(0, 10);
  if (!window.confirm(`Permanently recycle ALL symbols' intraday candles, fully expired calendar candles, raw captures, option snapshots and SYN+ journals dated before ${cutoff} UTC? Keeps latest 30 calendar days, overlapping calendar periods, Keep pins, current recovery data, volume ledgers and backups. Expired history and journal replay will be lost. Raw/options cleanup requires recording OFF. Expired candle/journal cleanup uses the shared retention lock while QNext runs. Does not stop live feeds.`)) return;
  storageMutationPending = true;
  const button = document.querySelector<HTMLButtonElement>('#recycle-storage')!;
  button.disabled = true;
  try {
    ++receiptGeneration;
    await api.recycleStorage();
    toast('30-day recycle requested. Follow the verified cleanup receipt.');
  } catch (error) {
    toast((error as Error).message, true);
  } finally {
    storageMutationPending = false;
    await loadStorageReceipt();
  }
});

document.querySelector('#storage-dated-datasets')!.addEventListener('click', async event => {
  const button = (event.target as Element).closest<HTMLButtonElement>('button[data-dataset-remove]');
  const scope = button?.dataset.datasetRemove;
  const date = button?.dataset.day;
  if (!button || !date || (scope !== 'raw' && scope !== 'options') || storageMutationPending) return;
  if (!window.confirm(`Permanently delete all active ${scope === 'raw' ? 'raw captures' : 'optional option snapshots'} for ${date} across all providers? Historical replay/research may be lost. Candles, SYN+ journals and backups are excluded. Online removal requires the relevant recording OFF.`)) return;
  storageMutationPending = true;
  button.disabled = true;
  try {
    await api.removeStorageDay(scope, date, scope);
    toast('Removal queued. Refresh storage to verify reclaimed bytes.');
  } catch (error) {
    toast((error as Error).message, true);
  } finally {
    storageMutationPending = false;
    await loadStorageReceipt();
  }
});

document.querySelector<HTMLDivElement>('#storage-days-list')!.addEventListener('click', async (event) => {
  const button = (event.target as Element).closest<HTMLButtonElement>('button[data-storage-action]');
  const symbol = latestStorageInventory?.symbol;
  const date = button?.dataset.day;
  const action = button?.dataset.storageAction;
  if (!button || !symbol || !date || !action || storageMutationPending) return;
  const record = latestStorageInventory?.days.find((day) => day.date === date);
  if (!record) return;
  let confirmed = false;
  if (action === 'keep') {
    confirmed = true;
  } else if (action === 'remove') {
    confirmed = window.confirm(
      `Permanently delete all eligible intraday candles (including 1s, 5s and 1m) for ${symbol} on ${date}? This is irreversible locally and charts/backtests may lose this date. Expired dates can be removed online; dates within the retained 30-day window require stopped maintenance. Calendar candles and external backups are excluded.`,
    );
  } else if (action === 'quarantine') {
    confirmed = window.confirm(
      `Remove ${symbol} on ${date} from active history? All its stored candle timeframes will be moved to quarantine. Charts/backtests may lose this day. Market Core must already be stopped. This does not free disk space.`,
    );
  } else if (action === 'restore') {
    confirmed = window.confirm(
      `Restore quarantined ${symbol} on ${date}? Market Core must already be stopped and the active day must be absent.`,
    );
  }
  if (!confirmed) return;
  button.disabled = true;
  storageMutationPending = true;
  const picker = document.querySelector<HTMLSelectElement>('#storage-symbol-select')!;
  picker.disabled = true;
  try {
    if (action === 'keep') {
      await api.keepStorageDay(symbol, date, button.dataset.keep === 'true');
    } else if (action === 'remove') {
      await api.removeStorageDay(symbol, date);
    } else if (action === 'quarantine' || action === 'restore') {
      await api.moveStorageDay(symbol, date, action);
    }
    await Promise.all([loadStorageDays(symbol), loadStorageHealth()]);
    toast(action === 'remove' ? `Removal requested for ${symbol} on ${date}. Refresh storage to verify the result.` : `Storage retention updated for ${symbol} on ${date}.`);
  } catch (error) {
    button.disabled = false;
    toast((error as Error).message, true);
  } finally {
    storageMutationPending = false;
    picker.disabled = false;
  }
});

async function refresh() {
  try {
    const view = document.body.dataset.opsView;
    const status = await api.status();
    renderStatus(status);
    if (view === 'diagnostics') await loadDiagnostics();
    if (view === 'market' || view === 'synthetic') await loadFeedStatus();
    if (view === 'candles') await loadHistoricalRepairStatus();
  } catch (error) {
    toast((error as Error).message, true);
  }
}

const marketLabels: Record<string, string> = {
  NIFTY: 'NIFTY · SYN · SYN+',
  BANKNIFTY: 'BANKNIFTY + BANKNIFTY-SYN',
  MIDCPNIFTY: 'MIDCPNIFTY + MIDCPNIFTY-SYN',
  FINNIFTY: 'FINNIFTY + FINNIFTY-SYN',
  SENSEX: 'SENSEX + SENSEX-SYN',
  BANKEX: 'BANKEX + BANKEX-SYN',
};

function renderActiveMarkets(available: string[], active: string[]) {
  const grid = document.querySelector<HTMLDivElement>('#active-markets-grid')!;
  const activeSet = new Set(active);
  const repairPicker = document.querySelector<HTMLSelectElement>('#repair-market')!;
  const previousMarket = repairPicker.value;
  repairPicker.replaceChildren(new Option('All active cash indices', ''), ...active.map(symbol => new Option(symbol, symbol)));
  repairPicker.value = activeSet.has(previousMarket) ? previousMarket : '';
  grid.innerHTML = available.map((symbol) => `
    <label class="market-toggle">
      <input type="checkbox" name="active-market" value="${symbol}" ${activeSet.has(symbol) ? 'checked' : ''} />
      <span>
        <strong>${storageEscape(marketLabels[symbol] ?? symbol)}</strong><small>${['SENSEX','BANKEX'].includes(symbol) ? 'BSE' : 'NSE'}</small>
        <small>${activeSet.has(symbol) ? 'ACTIVE' : 'DISABLED'}</small>
      </span>
    </label>
  `).join('');

  grid.querySelectorAll<HTMLInputElement>('input[name="active-market"]').forEach((input) => {
    input.addEventListener('change', () => {
      const label = input.closest<HTMLLabelElement>('.market-toggle');
      const small = label?.querySelector('small:last-child');
      if (small) small.textContent = input.checked ? 'SELECTED' : 'DISABLED';
    });
  });
}

let activeMarketsVersion: string | undefined;
async function loadActiveMarkets() {
  activeMarketsVersion = undefined;
  try {
    const state = await api.activeMarkets();
    activeMarketsVersion = state.version;
    renderActiveMarkets(state.available, state.active);
  } catch (error) {
    toast((error as Error).message, true);
  }
}

function selectedActiveMarkets() {
  return Array.from(
    document.querySelectorAll<HTMLInputElement>('input[name="active-market"]:checked'),
  ).map((input) => input.value);
}

function renderCandleTimeframes(
  available: string[],
  enabled: string[],
  protectedTimeframes: string[],
  defaults: string[],
) {
  const grid = document.querySelector<HTMLDivElement>('#candle-timeframes-grid')!;
  const enabledSet = new Set(enabled);
  const protectedSet = new Set(protectedTimeframes);
  const defaultSet = new Set(defaults);

  grid.dataset.defaults = JSON.stringify(defaults);
  const renderInterval = (timeframe: string) => {
    const locked = protectedSet.has(timeframe);
    const checked = enabledSet.has(timeframe) || locked;
    const detail = locked
      ? 'CORE / PROTECTED'
      : checked
        ? (defaultSet.has(timeframe) ? 'ENABLED / DEFAULT' : 'ENABLED')
        : 'DISABLED';
    return `
      <label class="market-toggle">
        <input
          type="checkbox"
          name="candle-timeframe"
          value="${timeframe}"
          ${checked ? 'checked' : ''}
          ${locked ? 'disabled data-protected="true"' : ''}
        />
        <span>
          <strong>${timeframe}</strong>
          <small>${detail}</small>
        </span>
      </label>
    `;
  };
  const core = ['1s', '5s', '1m'];
  const unique = Array.from(new Set(available));
  const advanced = unique.filter(tf => !core.includes(tf));
  const coreMarkup = core.filter(tf => unique.includes(tf)).map(renderInterval).join('');
  // A read-only fallback only when the server does not expose the canonical
  // interval. Never inject a second 5s input or invent a writable setting.
  const internal = unique.includes('5s') ? '' : '<div class="market-toggle"><span><strong>5s</strong><small>INTERNAL / LOCKED</small></span></div>';
  grid.innerHTML = '<div class="market-toggle-grid">' + coreMarkup + internal + '</div>' +
    (advanced.length ? '<details><summary>Advanced candle formation (' + advanced.length + ' intervals)</summary><div class="market-toggle-grid">' + advanced.map(renderInterval).join('') + '</div></details>' : '');

  grid.querySelectorAll<HTMLInputElement>('input[name="candle-timeframe"]').forEach((input) => {
    input.addEventListener('change', () => {
      const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
      if (small) small.textContent = input.checked ? 'ENABLED' : 'DISABLED';
    });
  });
}

let candleVersion: string | undefined;
async function loadCandleTimeframes() {
  candleVersion = undefined;
  document.getElementById("core-recording-symbols")!.replaceChildren();
  document.querySelector<HTMLButtonElement>('#candle-core-profile')!.disabled = true;
  try {
    const state = await api.candleTimeframes();
    candleVersion = state.version;
    renderCandleTimeframes(state.available, state.enabled, state.protected, state.defaults);
    const symbols = document.getElementById('core-recording-symbols')!;
    const disabled = new Set(state.one_second_disabled ?? []);
    for (const id of state.recording_ids ?? []) {
      const label = document.createElement('label');
      label.className = 'market-toggle';
      const input = document.createElement('input');
      input.type = 'checkbox'; input.name = 'core-recording-1s'; input.value = id;
      input.checked = !disabled.has(id);
      label.append(input, document.createTextNode(id));
      symbols.append(label);
    }
    document.querySelector<HTMLButtonElement>('#candle-core-profile')!.disabled = !coreRecordingSelection(state.available, state.enabled);
  } catch (error) {
    toast((error as Error).message, true);
  }
}

function selectedCandleTimeframes() {
  const selected = Array.from(
    document.querySelectorAll<HTMLInputElement>('input[name="candle-timeframe"]:checked'),
  ).map((input) => input.value);
  if (!selected.includes('1m')) selected.push('1m');
  return selected;
}

function renderChartTimeframes(
  available: string[],
  enabled: string[],
  candleEnabled: string[],
  defaults: string[],
) {
  const grid = document.querySelector<HTMLDivElement>('#chart-timeframes-grid')!;
  const enabledSet = new Set(enabled);
  const candleSet = new Set(candleEnabled);
  const defaultSet = new Set(defaults);

  grid.dataset.defaults = JSON.stringify(defaults);
  grid.dataset.candleEnabled = JSON.stringify(candleEnabled);
  grid.innerHTML = available.map((timeframe) => {
    const availableForChart = candleSet.has(timeframe);
    const checked = availableForChart && enabledSet.has(timeframe);
    const detail = !availableForChart
      ? 'CANDLE OFF'
      : checked
        ? (defaultSet.has(timeframe) ? 'VISIBLE / DEFAULT' : 'VISIBLE')
        : 'HIDDEN';
    return `
      <label class="market-toggle">
        <input
          type="checkbox"
          name="chart-timeframe"
          value="${timeframe}"
          ${checked ? 'checked' : ''}
          ${availableForChart ? '' : 'disabled data-candle-off="true"'}
        />
        <span>
          <strong>${timeframe}</strong>
          <small>${detail}</small>
        </span>
      </label>
    `;
  }).join('');

  grid.querySelectorAll<HTMLInputElement>('input[name="chart-timeframe"]').forEach((input) => {
    input.addEventListener('change', () => {
      const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
      if (small) small.textContent = input.checked ? 'VISIBLE' : 'HIDDEN';
    });
  });
}

let chartVersion: string | undefined;
async function loadChartTimeframes() {
  chartVersion = undefined;
  try {
    const state = await api.chartTimeframes();
    chartVersion = state.version;
    renderChartTimeframes(state.available, state.enabled, state.candleEnabled, state.defaults);
  } catch (error) {
    toast((error as Error).message, true);
  }
}

function selectedChartTimeframes() {
  return Array.from(
    document.querySelectorAll<HTMLInputElement>('input[name="chart-timeframe"]:checked'),
  ).map((input) => input.value);
}

let historyRepairSubmitting = false;
function renderHistoricalRepairStatus(response: HistoricalRepairStatusResponse) {
  const status = document.querySelector<HTMLDivElement>('#historical-repair-status')!;
  if (!response.ok || !response.body) {
    document.querySelectorAll<HTMLButtonElement>('[data-history-days]').forEach(button => { button.disabled = true; });
    status.innerHTML = `
      <div><span>Status</span>${badge(false, 'UNAVAILABLE')}</div>
      <div><span>Reason</span><strong>${storageEscape(response.error ?? 'History repair status unavailable')}</strong></div>
    `;
    return;
  }

  const body = response.body;
  document.querySelectorAll<HTMLButtonElement>('[data-history-days]').forEach(button => { button.disabled = Boolean(body.running) || historyRepairSubmitting; });
  const last = body.last_result;
  const totals = { scanned: 0, missing: 0, corrected: 0, unchanged: 0 };
  for (const market of last?.markets ?? []) {
    for (const counts of Object.values(market.timeframes ?? {})) {
      totals.scanned += counts.scanned ?? 0;
      totals.missing += counts.missing ?? 0;
      totals.corrected += counts.corrected ?? 0;
      totals.unchanged += counts.unchanged ?? 0;
    }
  }

  status.innerHTML = `
    <div><span>State</span>${badge(!body.last_error, body.running ? 'RUNNING' : body.last_error ? 'FAILED / PARTIAL' : last ? 'FINISHED' : 'NOT RUN')}</div>
    <div><span>Last window</span><strong>${last?.days ? `${last.days} days` : '—'}</strong></div>
    <div><span>Markets</span><strong>${last?.markets?.length ?? 0}</strong></div>
    <div><span>Scanned</span><strong>${totals.scanned}</strong></div>
    <div><span>Inserted</span><strong>${totals.missing}</strong></div>
    <div><span>Corrected</span><strong>${totals.corrected}</strong></div>
    <div><span>Unchanged</span><strong>${totals.unchanged}</strong></div>
    <div><span>Last error</span><strong>${storageEscape(body.last_error || 'none')}</strong></div>
  `;
}

function renderHistoricalRepairResult(result: HistoricalRepairResult, partial = false) {
  const target = document.querySelector<HTMLDivElement>('#historical-repair-result')!;
  const order = ['1m', '2m', '3m', '5m', '10m', '15m', '30m', '45m', '1h', '2h', '3h', '4h', '1D', '1W', '1M', '3M', '6M', '12M'];
  const rows = result.markets.map((market) => {
    const summary = order
      .filter((timeframe) => market.timeframes?.[timeframe])
      .map((timeframe) => {
        const counts = market.timeframes[timeframe];
        return `${timeframe}: +${counts.missing}, corrected ${counts.corrected}`;
      })
      .join(' · ');
    return `<div><strong>${storageEscape(market.symbol)}</strong> — ${summary || 'no completed bars in window'}</div>`;
  }).join('');
  target.innerHTML = `<div><strong>${result.days}-day repair ${partial ? 'partial / failed' : 'finished — source coverage not certified'}</strong></div>${rows}`;
}

async function loadHistoricalRepairStatus() {
  try {
    const response = await api.historicalRepairStatus();
    renderHistoricalRepairStatus(response);
    if (response.ok && response.body?.last_result && !response.body.running) {
      renderHistoricalRepairResult(response.body.last_result, Boolean(response.body.last_error));
    }
    return Boolean(response.ok && response.body?.running);
  } catch (error) {
    renderHistoricalRepairStatus({ ok: false, error: (error as Error).message });
    return false;
  }
}


const DEFAULT_PINE_V6_SCRIPT = [
  '//@version=6',
  'indicator("My QNext Indicator", overlay=true)',
  '',
  'fast = ta.ema(close, 9)',
  'slow = ta.ema(close, 21)',
  '',
  'plot(fast, "Fast EMA", color=color.aqua, linewidth=2)',
  'plot(slow, "Slow EMA", color=color.orange, linewidth=2)',
].join('\n');

function setCustomIndicatorKind(kind: CustomIndicator['kind']) {
  const pinePanel = document.querySelector<HTMLDivElement>('#pine-script-settings')!;
  const nativePanel = document.querySelector<HTMLDivElement>('#native-indicator-settings')!;
  const indie = kind === 'indie-v5';
  pinePanel.hidden = kind === 'adaptive-ema-qalg';
  document.getElementById('script-source-label')!.textContent = indie ? 'Indie Script v5 source' : 'Pine Script v6 source';
  document.getElementById('script-source-help')!.textContent = indie ? 'Begin with # indie:lang_version = 5.' : 'Paste an indicator() or strategy() script beginning with //@version=6.';
  const runtimeBadge = document.getElementById('script-runtime-badge')!;
  runtimeBadge.textContent = indie ? 'SOURCE ONLY' : 'WEB WORKER';
  runtimeBadge.classList.toggle('good', !indie);
  document.getElementById('pine-runtime-note')!.hidden = indie;
  document.getElementById('indie-source-actions')!.hidden = !indie;
  const enabled = document.querySelector<HTMLInputElement>('#custom-indicator-form input[name="enabled"]')!;
  enabled.disabled = indie;
  if (indie) enabled.checked = false;
  nativePanel.hidden = kind !== 'adaptive-ema-qalg';

  const saveButton = document.querySelector<HTMLButtonElement>('#save-custom-indicator')!;
  const form = document.querySelector<HTMLFormElement>('#custom-indicator-form')!;
  const editing = (form.elements.namedItem('editingId') as HTMLInputElement).value !== '';
  saveButton.textContent = indie ? (editing ? 'Update Indie source' : 'Save Indie source') : editing
    ? (kind === 'pine-v6' ? 'Update Pine script' : 'Update indicator')
    : (kind === 'pine-v6' ? 'Add Pine indicator' : 'Add indicator');
}

function customIndicatorFromForm(form: HTMLFormElement): CustomIndicator {
  const data = new FormData(form);
  const numberValue = (key: string) => Number(data.get(key));
  const kind = (form.elements.namedItem('kind') as HTMLSelectElement).value as CustomIndicator['kind'];
  const common = {
    id: String(data.get('id') ?? '').trim(),
    name: String(data.get('name') ?? '').trim(),
    category: 'QNext' as const,
    kind,
    enabled: data.get('enabled') === 'on',
    description: String(data.get('description') ?? '').trim(),
    attribution: String(data.get('attribution') ?? '').trim(),
    license: String(data.get('license') ?? '').trim(),
    licenseUrl: String(data.get('licenseUrl') ?? '').trim(),
  };

  if (kind === 'indie-v5') {
    return { ...common, language: 'indie', enabled: false, script: String(data.get('script') ?? '') };
  }
  if (kind === 'pine-v6') {
    return {
      ...common,
      language: 'pine',
      script: String(data.get('script') ?? '').replace(/\r\n/g, '\n'),
    };
  }

  return {
    ...common,
    language: 'qnext',
    defaults: {
      priceSource: String(data.get('priceSource') ?? 'close'),
      emaLength: numberValue('emaLength'),
      lookbackPeriod: numberValue('lookbackPeriod'),
      stddevMultiplier: numberValue('stddevMultiplier'),
      atrLength: numberValue('atrLength'),
      atrMultiplier: numberValue('atrMultiplier'),
      upColor: String(data.get('upColor') ?? '#00ffaa'),
      downColor: String(data.get('downColor') ?? '#ff0000'),
      colorBars: data.get('colorBars') === 'on',
    },
  };
}

function fillCustomIndicatorForm(indicator?: CustomIndicator, preferredKind: CustomIndicator['kind'] = 'pine-v6') {
  const form = document.querySelector<HTMLFormElement>('#custom-indicator-form')!;
  const set = (name: string, value: string | number) => {
    const input = form.elements.namedItem(name) as HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null;
    if (input) input.value = String(value);
  };
  const setChecked = (name: string, checked: boolean) => {
    const input = form.elements.namedItem(name) as HTMLInputElement | null;
    if (input) input.checked = checked;
  };
  const editing = form.elements.namedItem('editingId') as HTMLInputElement;
  const kind = indicator?.kind ?? preferredKind;
  const defaults = indicator?.defaults;

  editing.value = indicator?.id ?? '';
  set('name', indicator?.name ?? '');
  set('id', indicator?.id ?? '');
  set('kind', kind);
  set('priceSource', defaults?.priceSource ?? 'close');
  set('emaLength', defaults?.emaLength ?? 20);
  set('lookbackPeriod', defaults?.lookbackPeriod ?? 30);
  set('stddevMultiplier', defaults?.stddevMultiplier ?? 2);
  set('atrLength', defaults?.atrLength ?? 14);
  set('atrMultiplier', defaults?.atrMultiplier ?? 1.5);
  set('upColor', defaults?.upColor ?? '#00ffaa');
  set('downColor', defaults?.downColor ?? '#ff0000');
  set('script', indicator?.script ?? (kind === 'indie-v5' ? '# indie:lang_version = 5\n' : DEFAULT_PINE_V6_SCRIPT));
  set('description', indicator?.description ?? '');
  set('attribution', indicator?.attribution ?? '');
  set('license', indicator?.license ?? '');
  set('licenseUrl', indicator?.licenseUrl ?? '');
  setChecked('enabled', indicator?.enabled ?? true);
  setChecked('colorBars', defaults?.colorBars ?? true);

  if (!indicator && preferredKind === 'adaptive-ema-qalg') {
    set('name', 'Adaptive EMA [QALG]');
    set('id', 'adaptive-ema-qalg');
    set('description', 'Adaptive EMA trend overlay using EMA, standard deviation and ATR filters.');
    set('attribution', 'QuantAlgo');
    set('license', 'MPL-2.0');
    set('licenseUrl', 'https://mozilla.org/MPL/2.0/');
  }

  const idField = form.elements.namedItem('id') as HTMLInputElement;
  const kindField = form.elements.namedItem('kind') as HTMLSelectElement;
  idField.disabled = Boolean(indicator);
  kindField.disabled = indicator?.kind === 'indie-v5';
  setCustomIndicatorKind(kind);
  const editorTitle = document.querySelector<HTMLElement>('#indicator-editor-title');
  if (editorTitle) editorTitle.textContent = indicator ? `Edit: ${indicator.name}` : kind === 'indie-v5' ? 'New Indie script' : 'New Pine indicator';
}

function escapeIndicatorText(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#039;');
}

let editingIndicatorRevision: number | undefined;
let cachedIndicatorCatalog: { indicators: CustomIndicator[]; revision: number } = { indicators: [], revision: 0 };

// Render small self-contained SVGs, not glyph fonts, so actions stay aligned
// and retain explicit labels for keyboard and screen-reader users.
function indicatorActionIcon(action: 'edit' | 'toggle' | 'delete'): string {
  const paths = {
    edit: '<path d="m16.9 3.9 3.2 3.2M4 20l4.2-.8L20 7.4a2.2 2.2 0 0 0-3.1-3.1L5.1 16.1 4 20Z"/>',
    toggle: '<path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.8 0"/>',
    delete: '<path d="M3 6h18M8 6V4h8v2m3 0-1 14H6L5 6m5 4v7m4-7v7"/>',
  };
  return `<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${paths[action]}</svg>`;
}

function revealIndicatorEditor(): void {
  // Desktop editor is beside the library; only mobile needs intentional
  // scrolling after an explicit Edit/Add action. No deferred auto-scroll.
  if (window.matchMedia('(max-width: 960px)').matches) {
    document.querySelector('#indicator-editor-title')?.scrollIntoView({ behavior: 'auto', block: 'start' });
  }
}

function renderCustomIndicators(indicators: CustomIndicator[], revision: number) {
  const list = document.querySelector<HTMLDivElement>('#custom-indicator-list')!;
  const query = document.querySelector<HTMLInputElement>('#custom-indicator-search')?.value.trim().toLowerCase() ?? '';
  const matches = indicators.filter((indicator) =>
    [indicator.name, indicator.id, indicator.description ?? '', indicator.kind].some((field) =>
      field.toLowerCase().includes(query)
    )
  );
  const count = document.querySelector<HTMLElement>('#custom-indicator-count');
  if (count) count.textContent = query ? `${matches.length} of ${indicators.length}` : `${indicators.length} saved`;
  if (matches.length === 0) {
    list.innerHTML = query
      ? '<div class="ops-empty-state">No indicators match your search.</div>'
      : '<div class="ops-empty-state">No saved indicators yet. Add a Pine script to get started.</div>';
    return;
  }
  list.innerHTML = matches.map((indicator) => {
    const indie = indicator.kind === 'indie-v5';
    const runtime = indie ? 'Indie v5 · source only' : indicator.kind === 'pine-v6' ? 'Pine v6 · worker' : 'QNext native';
    const editLabel = indie || indicator.kind === 'pine-v6' ? 'Edit code' : 'Edit indicator';
    const toggleLabel = indicator.enabled ? 'Disable indicator' : 'Enable indicator';
    return `
      <div class="custom-indicator-row" data-indicator-id="${escapeIndicatorText(indicator.id)}">
        <div>
          <div class="line custom-indicator-title">
            <strong>${escapeIndicatorText(indicator.name)}</strong>
            ${badge(indie ? false : indicator.enabled, indie ? 'SOURCE ONLY' : indicator.enabled ? 'ENABLED' : 'DISABLED')}
          </div>
          <div class="muted">${escapeIndicatorText(indicator.id)} · ${runtime} · rev ${revision}</div>
        </div>
        <div class="actions indicator-row-actions" role="group" aria-label="Actions for ${escapeIndicatorText(indicator.name)}">
          <button type="button" class="indicator-icon-action" data-indicator-action="edit" data-indicator-id="${escapeIndicatorText(indicator.id)}"
            aria-label="${editLabel}: ${escapeIndicatorText(indicator.name)}" title="${editLabel}">${indicatorActionIcon('edit')}</button>
          ${indie ? '' : `<button type="button" class="indicator-icon-action ${indicator.enabled ? 'indicator-icon-pause' : 'indicator-icon-enable'}"
            data-indicator-action="toggle" data-indicator-id="${escapeIndicatorText(indicator.id)}"
            aria-label="${toggleLabel}: ${escapeIndicatorText(indicator.name)}" title="${toggleLabel}"
            aria-pressed="${indicator.enabled}">${indicatorActionIcon('toggle')}</button>`}
          <button type="button" class="indicator-icon-action indicator-icon-delete"
            data-indicator-action="delete" data-indicator-id="${escapeIndicatorText(indicator.id)}"
            aria-label="Delete indicator: ${escapeIndicatorText(indicator.name)}" title="Delete indicator">${indicatorActionIcon('delete')}</button>
        </div>
      </div>
    `;
  }).join('');

  list.querySelectorAll<HTMLButtonElement>('[data-indicator-action]').forEach((button) => {
    button.addEventListener('click', async () => {
      const id = button.dataset.indicatorId!;
      const indicator = indicators.find((item) => item.id === id);
      if (!indicator) return;
      const action = button.dataset.indicatorAction;

      if (action === 'edit') {
        fillCustomIndicatorForm(indicator);
        editingIndicatorRevision = revision;
        revealIndicatorEditor();
        return;
      }

      try {
        if (action === 'toggle') {
          if (indicator.kind === 'indie-v5') return;
          await api.updateCustomIndicator(id, { enabled: !indicator.enabled }, revision);
          toast(`${indicator.name} ${indicator.enabled ? 'disabled' : 'enabled'}`);
        } else if (action === 'delete') {
          if (!window.confirm(`Delete ${indicator.name}?`)) return;
          await api.deleteCustomIndicator(id, revision);
          toast(`${indicator.name} deleted`);
          fillCustomIndicatorForm();
        }
        await loadCustomIndicators();
      } catch (error) {
        toast((error as Error).message, true);
      }
    });
  });
}

async function loadCustomIndicators() {
  try {
    const catalog = await api.customIndicators();
    cachedIndicatorCatalog = { indicators: catalog.indicators, revision: catalog.revision };
    renderCustomIndicators(catalog.indicators, catalog.revision);
  } catch (error) {
    toast((error as Error).message, true);
  }
}

let sessionPolicyVersion = '';
const sessionPolicyForm = document.querySelector<HTMLFormElement>('#session-policy-form')!;
const sessionPolicySubmit = sessionPolicyForm.querySelector<HTMLButtonElement>('button[type="submit"]')!;

const sessionCalendarForm = document.querySelector<HTMLFormElement>('#session-calendar-form')!;
const sessionCalendarSubmit = sessionCalendarForm.querySelector<HTMLButtonElement>('button[type="submit"]')!;

const rollbackRule = document.querySelector<HTMLButtonElement>('#rollback-session-rule')!;
const rollbackCalendar = document.querySelector<HTMLButtonElement>('#rollback-calendar-year')!;

async function loadSessionPolicy(): Promise<void> {
  sessionPolicySubmit.disabled = true;
  sessionCalendarSubmit.disabled = true;
  rollbackRule.disabled = true;
  rollbackCalendar.disabled = true;
  sessionPolicyVersion = '';
  const status = document.querySelector<HTMLElement>('#session-policy-status')!;
  try {
    const result = await api.getSessionPolicy();
    sessionPolicyVersion = result.policy.version;
    status.textContent = result.policy.version + '\n' + (result.policy.rules.length
      ? result.policy.rules.map(rule => rule.effective_from + ' · 15:' + String(rule.derivative_close_minute).padStart(2, '0') + ' · expiry 15:' + String(rule.index_expiry_close_minute || 30).padStart(2, '0') + ' · ' + rule.source).join('\n')
      : 'Built-in historical rules; no custom rule.');
    status.textContent += '\n' + (result.policy.calendar_years ?? []).map(year => year.calendar_id + ' · ' + year.year + ' · ' + year.holidays.length + ' holidays · ' + year.source).join('\n');
    sessionPolicySubmit.disabled = false;
    sessionCalendarSubmit.disabled = false;
    rollbackRule.disabled = result.policy.rules.length === 0;
    rollbackCalendar.disabled = (result.policy.calendar_years?.length ?? 0) === 0;
  } catch (error) {
    status.textContent = 'Policy unavailable: ' + (error as Error).message;
  }
}

document.querySelector('#session-policy-reload')!.addEventListener('click', () => void loadSessionPolicy());
sessionPolicyForm.addEventListener('submit', async event => {
  event.preventDefault();
  if (!sessionPolicyVersion) return;
  const form = new FormData(sessionPolicyForm);
  const close = String(form.get('close') ?? '');
  if (!/^15:(3[0-9]|4[0-9]|5[0-9])$/.test(close)) {
    toast('Close must be between 15:30 and 15:59 IST.', true);
    return;
  }
  const expiry = String(form.get('expiry') ?? '');
  if (!/^15:(3[0-9]|4[0-9]|5[0-9])$/.test(expiry) || expiry > close) {
    toast('Expiry close must be at or before derivative close.', true);
    return;
  }
  sessionPolicySubmit.disabled = true;
  try {
    await api.appendSessionPolicy({
      expected_version: sessionPolicyVersion,
      effective_from: String(form.get('effective_from') ?? ''),
      derivative_close_minute: Number(close.slice(3)),
      index_expiry_close_minute: Number(expiry.slice(3)),
      source: String(form.get('source') ?? '').trim(),
    });
    sessionPolicyForm.reset();
    toast('Future rule saved. Verify the loaded runtime policy version before its effective date.');
  } catch (error) {
    toast((error as Error).message, true);
  } finally {
    await loadSessionPolicy();
  }
});

sessionCalendarForm.addEventListener('submit', async event => {
  event.preventDefault();
  if (!sessionPolicyVersion) return;
  const form = new FormData(sessionCalendarForm);
  const holidays = String(form.get('holidays') ?? '').split(/\r?\n/).filter(line => line.trim()).map(line => {
    const comma = line.indexOf(',');
    return { date: comma < 0 ? '' : line.slice(0, comma).trim(), name: comma < 0 ? '' : line.slice(comma + 1).trim() };
  }).sort((a, b) => a.date.localeCompare(b.date));
  sessionCalendarSubmit.disabled = true;
  sessionPolicySubmit.disabled = true;
  try {
    await api.appendSessionPolicy({
      expected_version: sessionPolicyVersion,
      calendar_year: {
        calendar_id: String(form.get('calendar_id') ?? ''),
        year: Number(form.get('year')),
        source: String(form.get('source') ?? '').trim(),
        holidays,
      },
    });
    sessionCalendarForm.reset();
    toast('Calendar saved. Verify loaded policy version and official notice before activation.');
  } catch (error) {
    toast((error as Error).message, true);
  } finally {
    await loadSessionPolicy();
  }
});

async function rollbackSessionEntry(kind: 'rule' | 'calendar'): Promise<void> {
  if (!sessionPolicyVersion || !window.confirm('Remove the last future ' + kind + '? Active and historical entries will be rejected.')) return;
  rollbackRule.disabled = true;
  rollbackCalendar.disabled = true;
  sessionPolicySubmit.disabled = true;
  sessionCalendarSubmit.disabled = true;
  try {
    await api.appendSessionPolicy({ expected_version: sessionPolicyVersion, rollback_last: kind });
    toast('Future entry removed. Verify the loaded runtime policy version.');
  } catch (error) {
    toast((error as Error).message, true);
  } finally {
    await loadSessionPolicy();
  }
}
rollbackRule.addEventListener('click', () => void rollbackSessionEntry('rule'));
rollbackCalendar.addEventListener('click', () => void rollbackSessionEntry('calendar'));

let configEditorVersion: string | undefined;
async function loadConfig() {
  try {
    const { config, version } = await api.configSnapshot();
    configEditorVersion = version;
    document.querySelector<HTMLTextAreaElement>('#config-editor')!.value =
      JSON.stringify(config, null, 2);
  } catch (error) {
    toast((error as Error).message, true);
  }
}


document.querySelector<HTMLInputElement>('#custom-indicator-search')?.addEventListener('input', () => {
  renderCustomIndicators(cachedIndicatorCatalog.indicators, cachedIndicatorCatalog.revision);
});
const labButton = document.querySelector<HTMLButtonElement>('#indicator-lab-open')!;
const labHost = document.querySelector<HTMLDivElement>('#indicator-lab-host')!;
function closeIndicatorChart(): void {
  labHost.querySelector('iframe')?.remove();
  labHost.hidden = true;
  labButton.setAttribute('aria-expanded', 'false');
  labButton.textContent = 'Open test chart';
}
labButton.addEventListener('click', () => {
  if (!labHost.hidden) { closeIndicatorChart(); return; }
  const chart = document.createElement('iframe');
  chart.title = 'Historical QNeXT Indicator Lab';
  chart.src = '/qnext/?indicator_lab=1';
  labHost.append(chart);
  labHost.hidden = false;
  labButton.setAttribute('aria-expanded', 'true');
  labButton.textContent = 'Close test chart';
});
new MutationObserver(() => {
  if (document.body.dataset.opsView !== 'indicators' && !labHost.hidden) closeIndicatorChart();
}).observe(document.body, {attributes:true, attributeFilter:['data-ops-view']});
document.querySelector('#reload-custom-indicators')!.addEventListener('click', () => void loadCustomIndicators());
document.querySelector('#add-pine-indicator')!.addEventListener('click', () => {
  fillCustomIndicatorForm(undefined, 'pine-v6');
  revealIndicatorEditor();
});
document.querySelector('#add-indie-indicator')!.addEventListener('click', () => {
  fillCustomIndicatorForm(undefined, 'indie-v5');
  revealIndicatorEditor();
});
const indieImport = document.querySelector<HTMLInputElement>('#indie-source-import')!;
indieImport.addEventListener('change', async () => {
  const file = indieImport.files?.[0];
  indieImport.value = '';
  if (!file) return;
  if (file.size > 262144) { toast('Indie source must be 256 KiB or smaller', true); return; }
  try {
    const source = await file.text();
    const form = document.querySelector<HTMLFormElement>('#custom-indicator-form')!;
    if ((form.elements.namedItem('kind') as HTMLSelectElement).value !== 'indie-v5') return;
    if (!window.confirm('Replace the current editor contents with the imported source?')) return;
    (form.elements.namedItem('script') as HTMLTextAreaElement).value = source;
  } catch (error) { toast((error as Error).message, true); }
});
document.querySelector('#indie-source-export')!.addEventListener('click', () => {
  const form = document.querySelector<HTMLFormElement>('#custom-indicator-form')!;
  if ((form.elements.namedItem('kind') as HTMLSelectElement).value !== 'indie-v5') return;
  const source = (form.elements.namedItem('script') as HTMLTextAreaElement).value;
  const name = (form.elements.namedItem('id') as HTMLInputElement).value.replace(/[^a-z0-9-]/g, '') || 'qnext-indie';
  const url = URL.createObjectURL(new Blob([source], { type: 'text/plain;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = name + '.indie';
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
});
document.querySelector('#cancel-custom-indicator')!.addEventListener('click', () => fillCustomIndicatorForm());
document.querySelector<HTMLSelectElement>('#custom-indicator-kind')!.addEventListener('change', (event) => {
  setCustomIndicatorKind((event.currentTarget as HTMLSelectElement).value as CustomIndicator['kind']);
});
document.querySelector<HTMLFormElement>('#custom-indicator-form')!.addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.currentTarget as HTMLFormElement;
  const editingId = (form.elements.namedItem('editingId') as HTMLInputElement).value;
  const indicator = customIndicatorFromForm(form);
  try {
    if (editingId) {
      if (editingIndicatorRevision === undefined) throw new Error('Reload the indicator before editing.');
      await api.updateCustomIndicator(editingId, indicator, editingIndicatorRevision);
      toast(`${indicator.name} updated`);
    } else {
      await api.createCustomIndicator(indicator, cachedIndicatorCatalog.revision);
      toast(`${indicator.name} added`);
    }
    fillCustomIndicatorForm();
    await loadCustomIndicators();
  } catch (error) {
    toast((error as Error).message, true);
  }
});

document.querySelector('#refresh')!.addEventListener('click', () => void refresh());
document.querySelector('#refresh-feed')!.addEventListener('click', () => void loadFeedStatus());
document.querySelector('#refresh-symbol-universes')!.addEventListener('click', () => void loadFeedStatus());
document.querySelector('#refresh-okx-gold')!.addEventListener('click', () => void loadOKXGold());
document.querySelector('#save-okx-gold')!.addEventListener('click', async () => {
  const checkbox = document.querySelector<HTMLInputElement>('#okx-gold-enabled')!;
  const button = document.querySelector<HTMLButtonElement>('#save-okx-gold')!;
  const enabled = checkbox.checked;
  if (!window.confirm(`Save OKX XAUUSD as ${enabled ? 'ON' : 'OFF'} and restart Market Core? Existing NSE/BSE feeds will briefly reconnect.`)) {
    await loadOKXGold();
    return;
  }
  button.disabled = true;
  checkbox.disabled = true;
  try {
    const result = await api.saveOKXGold(enabled);
    toast(result.changed
      ? `OKX XAUUSD saved ${enabled ? 'ON' : 'OFF'}. Market Core restart ${result.restart_queued ? 'queued' : 'requested'}; check live status after reconnect.`
      : 'OKX XAUUSD configuration is already up to date.');
    await loadOKXGold();
    await loadFeedStatus();
  } catch (error) {
    toast((error as Error).message, true);
    await loadOKXGold();
  }
});

document.querySelector('#refresh-okx-swap')!.addEventListener('click', () => void loadOKXSwap());
document.querySelector('#save-okx-swap')!.addEventListener('click', async () => {
  const checkbox = document.querySelector<HTMLInputElement>('#okx-swap-enabled')!;
  const button = document.querySelector<HTMLButtonElement>('#save-okx-swap')!;
  const enabled = checkbox.checked;
  if (!window.confirm(`Save OKX XAU-USDT-SWAP as ${enabled ? 'ON' : 'OFF'} and restart Market Core? Existing NSE/BSE feeds will briefly reconnect.`)) {
    await loadOKXSwap();
    return;
  }
  button.disabled = true;
  checkbox.disabled = true;
  try {
    const result = await api.saveOKXSwap(enabled);
    toast(result.changed
      ? `OKX XAU-USDT-SWAP saved ${enabled ? 'ON' : 'OFF'}. Market Core restart ${result.restart_queued ? 'queued' : 'requested'}; check live status after reconnect.`
      : 'OKX XAU-USDT-SWAP configuration is already up to date.');
    await loadOKXSwap();
    await loadFeedStatus();
  } catch (error) {
    toast((error as Error).message, true);
    await loadOKXSwap();
  }
});

document.querySelector('#probe-stream')!.addEventListener('click', () => void probeBrowserStream());
document.querySelector('#verify-dhan')!.addEventListener('click', async () => {
  const resultEl = document.querySelector<HTMLSpanElement>('#dhan-standby-result')!;
  try {
    const result = await api.verifyDhanStandby();
    const age = typeof result.ageMs === 'number'
      ? (result.ageMs < 1000 ? '<1s' : `${Math.floor(result.ageMs / 1000)}s`)
      : 'n/a';
    resultEl.textContent = result.ok
      ? `PASS — Dhan fresh (${age}), received ${result.received ?? 0}, errors ${result.errors ?? 0}, authority ${result.authority ?? 'unknown'}.`
      : `WAIT — ${result.reason ?? 'Dhan standby not ready'}.`;
    toast(
      result.ok
        ? (result.safeForFailoverDrill ? 'Dhan standby PASS; safe for a controlled failover drill.' : 'Dhan standby is fresh.')
        : (result.reason ?? 'Dhan standby not ready'),
      !result.ok,
    );
    await loadFeedStatus();
  } catch (error) {
    resultEl.textContent = `ERROR — ${(error as Error).message}`;
    toast((error as Error).message, true);
  }
});
document.querySelector('#refresh-diagnostics')!.addEventListener('click', () => void loadDiagnostics());
document.querySelector('#copy-diagnostics')!.addEventListener('click', async () => {
  const log = document.querySelector<HTMLPreElement>('#diagnostics-log')!;
  const metadata = [
    `Log path: ${log.dataset.logPath ?? ''}`,
    `Binary path: ${log.dataset.binaryPath ?? ''}`,
    '',
  ].join('\n');
  try {
    await navigator.clipboard.writeText(metadata + log.textContent);
    toast('Runtime diagnostics copied');
  } catch {
    toast('Copy failed. Select the diagnostic text manually.', true);
  }
});
document.querySelector('#load-config')!.addEventListener('click', () => void loadConfig());
document.querySelector('#reload-active-markets')!.addEventListener('click', () => void loadActiveMarkets());
document.querySelector('#reload-candle-timeframes')!.addEventListener('click', () => void loadCandleTimeframes());
document.querySelector('#reload-chart-timeframes')!.addEventListener('click', () => void loadChartTimeframes());
document.querySelector('#candle-defaults')!.addEventListener('click', () => {
  const grid = document.querySelector<HTMLDivElement>('#candle-timeframes-grid')!;
  const defaults = new Set<string>(JSON.parse(grid.dataset.defaults ?? '[]'));
  defaults.add('1m');
  grid.querySelectorAll<HTMLInputElement>('input[name="candle-timeframe"]').forEach((input) => {
    input.checked = defaults.has(input.value) || input.dataset.protected === 'true';
    const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
    if (small) {
      small.textContent = input.dataset.protected === 'true'
        ? 'CORE / PROTECTED'
        : input.checked
          ? 'ENABLED / DEFAULT'
          : 'DISABLED';
    }
  });
});
document.querySelector('#candle-core-profile')!.addEventListener('click', () => {
  const grid = document.querySelector<HTMLDivElement>('#candle-timeframes-grid')!;
  const inputs = Array.from(grid.querySelectorAll<HTMLInputElement>('input[name="candle-timeframe"]'));
  const selection = coreRecordingSelection(inputs.map(input => input.value), inputs.filter(input => input.checked || input.dataset.protected === 'true').map(input => input.value));
  if (!selection) {
    toast('Core intervals unavailable.', true);
    return;
  }
  for (const input of inputs) {
    if (!input.checked && selection.includes(input.value)) {
      input.checked = true;
      input.dispatchEvent(new Event('change'));
    }
  }
  toast('Preset selected. Review and save settings. This adds core intervals; it does not disable higher timeframes.');
});
document.querySelector('#save-candle-timeframes')!.addEventListener('click', async () => {
  try {
    const inputs = Array.from(document.querySelectorAll<HTMLInputElement>('input[name="core-recording-1s"]'));
    const disabled = inputs.length ? inputs.filter(input => !input.checked).map(input => input.value) : undefined;
    if (!candleVersion) throw new Error('Reload candle settings before saving.');
    const saved = await api.saveCandleTimeframes(selectedCandleTimeframes(), disabled, candleVersion);
    candleVersion = undefined;
    toast(`Candle timeframes saved: ${saved.enabled.join(', ')}. Restart from System Health to activate.`);
    await loadCandleTimeframes();
    await loadChartTimeframes();
    await refresh();
  } catch (error) {
    toast((error as Error).message, true);
  }
});
document.querySelector('#chart-defaults')!.addEventListener('click', () => {
  const grid = document.querySelector<HTMLDivElement>('#chart-timeframes-grid')!;
  const defaults = new Set<string>(JSON.parse(grid.dataset.defaults ?? '[]'));
  const candleEnabled = new Set<string>(JSON.parse(grid.dataset.candleEnabled ?? '[]'));
  grid.querySelectorAll<HTMLInputElement>('input[name="chart-timeframe"]').forEach((input) => {
    input.checked = candleEnabled.has(input.value) && defaults.has(input.value);
    const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
    if (small) {
      small.textContent = input.dataset.candleOff === 'true'
        ? 'CANDLE OFF'
        : input.checked
          ? 'VISIBLE / DEFAULT'
          : 'HIDDEN';
    }
  });
});
document.querySelector('#save-chart-timeframes')!.addEventListener('click', async () => {
  const enabled = selectedChartTimeframes();
  if (enabled.length === 0) {
    toast('At least one chart display timeframe must remain enabled.', true);
    return;
  }
  try {
    if (!chartVersion) throw new Error('Reload chart settings before saving.');
    const saved = await api.saveChartTimeframes(enabled, chartVersion);
    chartVersion = undefined;
    toast(`Chart display timeframes saved: ${saved.enabled.join(', ')}. Restart from System Health to activate.`);
    await loadChartTimeframes();
    await refresh();
  } catch (error) {
    toast((error as Error).message, true);
  }
});
document.querySelector('#refresh-history-repair')!.addEventListener('click', () => void loadHistoricalRepairStatus());
document.querySelectorAll<HTMLButtonElement>('[data-history-days]').forEach((button) => {
  button.addEventListener('click', async () => {
    if (historyRepairSubmitting) return;
    historyRepairSubmitting = true;
    const days = Number(button.dataset.historyDays) as 3 | 7 | 15 | 30;
    document.querySelectorAll<HTMLButtonElement>('[data-history-days]').forEach((item) => {
      item.disabled = true;
    });
    try {
      toast(`Running ${days}-day historical repair...`);
      const market = document.querySelector<HTMLSelectElement>('#repair-market')!.value;
      const intraday = document.querySelector<HTMLInputElement>('#repair-intraday')!.checked;
      const result = await api.runHistoricalRepair(days, market ? [market] : [], intraday);
      renderHistoricalRepairResult(result);
      await loadHistoricalRepairStatus();
      toast(`${days}-day historical repair completed.`);
    } catch (error) {
      document.querySelector<HTMLDivElement>('#historical-repair-result')!.textContent = 'Repair request failed or disconnected: ' + (error as Error).message + '. Check the server status before retrying.';
      toast((error as Error).message, true);
      await loadHistoricalRepairStatus();
    } finally {
      historyRepairSubmitting = false;
      await loadHistoricalRepairStatus();
    }
  });
});
document.querySelector('#nifty-only')!.addEventListener('click', () => {
  document.querySelectorAll<HTMLInputElement>('input[name="active-market"]').forEach((input) => {
    input.checked = input.value === 'NIFTY';
    const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
    if (small) small.textContent = input.checked ? 'ACTIVE' : 'DISABLED';
  });
});
document.querySelector('#enable-all-markets')!.addEventListener('click', () => {
  document.querySelectorAll<HTMLInputElement>('input[name="active-market"]').forEach((input) => {
    input.checked = true;
    const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
    if (small) small.textContent = 'ACTIVE';
  });
});
document.querySelector('#save-active-markets')!.addEventListener('click', async () => {
  const active = selectedActiveMarkets();
  if (active.length === 0) {
    toast('At least one market must remain active.', true);
    return;
  }
  try {
    if (!activeMarketsVersion) throw new Error('Reload market settings before saving.');
    const saved = await api.saveActiveMarkets(active, activeMarketsVersion);
    activeMarketsVersion = undefined;
    toast(`Active markets saved: ${saved.active.join(', ')}. Restart from System Health to activate.`);
    await loadActiveMarkets();
    await refresh();
  } catch (error) {
    toast((error as Error).message, true);
  }
});
document.querySelectorAll<HTMLButtonElement>('[data-open-runtime]').forEach(button => {
  button.addEventListener('click', () => {
    document.querySelector<HTMLButtonElement>('[data-ops-nav="runtime"]')?.click();
    toast('Use Restart in System Health to apply saved configuration. Verify the operation receipt.');
  });
});
document.querySelector('#copy-cron')!.addEventListener('click', async () => {
  const command = document.querySelector<HTMLElement>('#cron-command')!.textContent?.trim() ?? '';
  if (!command) {
    toast('Cron entry is not available yet.', true);
    return;
  }
  try {
    await navigator.clipboard.writeText(command);
    toast('Cron entry copied');
  } catch {
    toast('Copy failed. Select the cron entry manually.', true);
  }
});

document.querySelectorAll<HTMLButtonElement>('[data-service]').forEach((button) => {
  button.addEventListener('click', async () => {
    if (runtimeCommandPending) return;
    runtimeCommandPending = true;
    document.querySelectorAll<HTMLButtonElement>('[data-service]').forEach(control => { control.disabled = true; });
    try {
      const action = button.dataset.service as ServiceAction;
      const result = await api.service(action);
      const queued = result.operation?.state === 'QUEUED' || result.output.toLowerCase().includes('queued');
      toast(queued
        ? `Service ${action} queued; the cron supervisor will apply it on its next run.`
        : `Service ${action} command returned; verify runtime state.`);
    } catch (error) {
      toast((error as Error).message, true);
    } finally {
      runtimeCommandPending = false;
      await refresh();
    }
  });
});

document.querySelector('#smoke')!.addEventListener('click', async () => {
  try {
    const result = await api.smoke();
    toast(result.ok ? 'Smoke test PASS' : 'Smoke test reported failures', !result.ok);
    await refresh();
  } catch (error) {
    toast((error as Error).message, true);
  }
});

document.querySelector('#activate')!.addEventListener('click', async () => {
  const version = document.querySelector<HTMLSelectElement>('#release-select')!.value;
  if (!version) {
    toast('No release selected', true);
    return;
  }
  try {
    await api.activateRelease(version);
    toast(`Activated release ${version}`);
    await refresh();
  } catch (error) {
    toast((error as Error).message, true);
  }
});

document.querySelector('#rollback')!.addEventListener('click', async () => {
  try {
    await api.rollback();
    toast('Rollback completed');
    await refresh();
  } catch (error) {
    toast((error as Error).message, true);
  }
});

document.querySelector('#save-config')!.addEventListener('click', async () => {
  try {
    const editor = document.querySelector<HTMLTextAreaElement>('#config-editor')!;
    const parsed = JSON.parse(editor.value) as Record<string, unknown>;
    if (!configEditorVersion) throw new Error('Load the current configuration before saving.');
    await api.saveConfig(parsed, configEditorVersion);
    configEditorVersion = undefined;
    await loadConfig();
    toast('Configuration saved. Restart Market Core to apply.');
  } catch (error) {
    toast((error as Error).message, true);
  }
});

const secretForm = document.querySelector<HTMLFormElement>('#secret-form')!;
secretForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = new FormData(secretForm);
  const secrets: Record<string, string> = {};
  for (const [key, value] of form.entries()) {
    const stringValue = String(value).trim();
    if (stringValue) {
      secrets[key] = stringValue;
    }
  }
  if (Object.keys(secrets).length === 0) {
    toast('Enter at least one secret', true);
    return;
  }
  try {
    const result = await api.saveSecrets(secrets);
    const resilienceNote = result.resilienceConfigured
      ? ' Dhan NIFTY standby configuration created.'
      : '';
    toast(`Stored: ${result.stored.join(', ')}.${resilienceNote} Restart Market Core to apply.`);
    secretForm.reset();
  } catch (error) {
    toast((error as Error).message, true);
  }
});

// Load expensive storage inventory only on entering its route. The shell
// mounts after main, so observe just the route attribute (not the DOM subtree).
let lastStorageView = '';
function refreshStorageOnEntry(): void {
  const view = document.body.dataset.opsView ?? '';
  if (view === lastStorageView) return;
  lastStorageView = view;
  if (view === 'storage') {
    void loadStorageReceipt();
    void loadStorageHealth();
    void loadStoragePolicy();
    void loadStorageDays(document.querySelector<HTMLSelectElement>('#storage-symbol-select')?.value || undefined);
  }
}
new MutationObserver(refreshStorageOnEntry).observe(document.body, { attributes: true, attributeFilter: ['data-ops-view'] });
refreshStorageOnEntry();
document.querySelector<HTMLDetailsElement>('#storage-candle-details')!.addEventListener('toggle', event => {
  if ((event.currentTarget as HTMLDetailsElement).open && document.body.dataset.opsView === 'storage') void loadStorageDays(document.querySelector<HTMLSelectElement>('#storage-symbol-select')?.value || undefined);
});

// Load editor data only on its own route, once until an explicit refresh.
// Never overwrite an unsaved editor merely because the operator navigates.
const initializedViews = new Set<string>();
function loadSelectedView(): void {
  const view = document.body.dataset.opsView ?? '';
  if (!view || initializedViews.has(view)) return;
  initializedViews.add(view);
  const jobs: Promise<unknown>[] = [];
  if (view === 'routing') jobs.push(loadConfig());
  if (view === 'sessions') jobs.push(loadSessionPolicy());
  if (view === 'market') jobs.push(loadActiveMarkets(), probeBrowserStream());
  if (view === 'candles') jobs.push(loadActiveMarkets(), loadCandleTimeframes(), loadHistoricalRepairStatus());
  if (view === 'settings') jobs.push(loadChartTimeframes());
  if (view === 'indicators') jobs.push(loadCustomIndicators());
  if (view === 'diagnostics' || view === 'releases') jobs.push(refresh());
  void Promise.allSettled(jobs);
}

pollPage('candles', 5000, async () => { if (!historyRepairSubmitting) await loadHistoricalRepairStatus(); });
pollPage('runtime', 5000, async () => {
  if (runtimeCommandPending) return;
  try { renderStatus(await api.status()); } catch (error) {
    document.getElementById('runtime-operation-result')!.textContent = 'Runtime verification unavailable: ' + (error as Error).message;
  }
});
pollPage('storage', 15000, async () => {
  if (storageMutationPending || !cleanupVisible()) return;
  const previous = latestStorageReceipt?.manual_remove;
  await loadStorageReceipt();
  const receipt = latestStorageReceipt?.manual_remove;
  if (previous?.deleted_files !== receipt?.deleted_files || previous?.state !== receipt?.state) {
    await Promise.all([loadStorageDays(latestStorageInventory?.symbol ?? undefined), loadStorageHealth()]);
  }
});
let marketOverviewPending = false;
pollPage('market', 5000, async () => {
  if (marketOverviewPending || document.visibilityState !== 'visible' || document.body.dataset.opsView !== 'market' || document.body.dataset.marketScope !== 'india') return;
  marketOverviewPending = true;
  try { await loadFeedStatus(); } finally { marketOverviewPending = false; }
});
document.addEventListener('qnext-market-scope', () => {
  if (document.body.dataset.marketScope === 'other') { void loadOKXGold(); void loadOKXSwap(); }
  else void loadFeedStatus();
});

new MutationObserver(loadSelectedView).observe(document.body, { attributes: true, attributeFilter: ['data-ops-view'] });
loadSelectedView();

