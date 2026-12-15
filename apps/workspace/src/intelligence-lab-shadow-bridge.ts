import { captureActiveChartLabSnapshot } from './intelligence-lab-snapshot';
import {
  augmentPineIntelligenceContracts,
  type LabHistoryFetcher,
} from './pine-intelligence-contract';
import type { QNextCanonicalBar, QNextRange } from './qnext-provider';

interface WorkspaceLike {
  getState: () => unknown;
  chart: {
    indicators: () => Array<{
      id: string;
      title: string;
      visible: boolean;
      source?: string;
      nativeType?: string;
      inputs?: readonly { key: string; defval?: unknown }[];
      inputValues?: () => Record<string, unknown>;
      context: (select?: string[]) => Promise<unknown>;
    }>;
  };
}

interface ShadowTarget {
  experiment_id: string;
  instrument_id: string;
  timeframe: string;
  indicator_configuration_hash: string;
  feature_schema_version: string;
  horizon_bars: number;
  started_at_ms: number;
  lifecycle_state?: 'SHADOW' | 'CERTIFIED';
}

type CanonicalBarFetcher = (
  instrumentID: string,
  timeframe: string,
  range?: QNextRange,
) => Promise<QNextCanonicalBar[]>;

const TARGET_REFRESH_MS = 15_000;
const SHADOW_POLL_MS = 2_000;
const SHADOW_HISTORY_ROWS = 128;
const STORAGE_KEY = 'qnext-intelligence-lab-shadow-last-v1';

export function mountIntelligenceLabShadowBridge(
  workspace: WorkspaceLike,
  resolveInstrumentID: (symbol: string) => Promise<string>,
  fetchCanonicalBars: CanonicalBarFetcher,
  fetchBars: LabHistoryFetcher,
): () => void {
  let stopped = false;
  let targets: ShadowTarget[] = [];
  let targetRefreshTimer: ReturnType<typeof setTimeout> | undefined;
  let shadowTimer: ReturnType<typeof setTimeout> | undefined;
  let targetRefreshInFlight = false;
  let shadowInFlight = false;
  const lastQueued = loadLastQueued();
  const advisory = document.createElement('aside');
  advisory.hidden = true;
  advisory.setAttribute('aria-label','Certified Intelligence advisory');
  advisory.style.cssText='position:fixed;right:16px;bottom:72px;z-index:1000;max-width:300px;padding:10px;border:1px solid #64748b;border-radius:8px;background:#111827;color:#f1f5f9;font:12px system-ui';
  document.body.append(advisory);
  let lastAdvisoryFetch = 0;
  const hideAdvisory = () => { advisory.hidden=true; advisory.textContent=''; };


  const refreshTargets = async () => {
    if (stopped || targetRefreshInFlight) return;
    targetRefreshInFlight = true;
    try {
      const response = await fetch(
        '/qnext/admin/api/index.php?route=%2Fintelligence-lab%2Fshadow-targets',
        {
          credentials: 'same-origin',
          cache: 'no-store',
          headers: { Accept: 'application/json' },
        },
      );
      if (response.status === 403) {
        hideAdvisory();
        targets = [];
        return;
      }
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const payload = (await response.json()) as { targets?: unknown };
      targets = Array.isArray(payload.targets)
        ? payload.targets.filter(isShadowTarget)
        : [];
    } catch {
      // Best-effort observer: retry target discovery at the normal cadence.
    } finally {
      targetRefreshInFlight = false;
      if (!stopped) {
        targetRefreshTimer = setTimeout(refreshTargets, TARGET_REFRESH_MS);
      }
    }
  };

  const tick = async () => {
    if (stopped || shadowInFlight) return;
    shadowInFlight = true;
    try {
      if (document.visibilityState !== 'visible' || targets.length === 0) { hideAdvisory(); return; }

      const active = activeMarket(workspace.getState());
      if (!active) { hideAdvisory(); return; }
      const instrumentID = await resolveInstrumentID(active.symbol);
      const matching = targets.filter(
        (target) =>
          target.instrument_id === instrumentID &&
          target.timeframe === active.timeframe,
      );
      if (matching.length === 0) { hideAdvisory(); return; }

      const stepMs = timeframeMs(active.timeframe);
      const now = Date.now();
      const canonical = await fetchCanonicalBars(
        instrumentID,
        active.timeframe,
        {
          from: now - Math.max(stepMs * 16, 2 * 60 * 60 * 1_000),
          to: now,
          limit: 4,
        },
      );
      const latest = canonical
        .filter(
          (bar) =>
            bar.final &&
            (bar.quality === 'GOOD' || bar.quality === 'RECOVERED'),
        )
        .at(-1);
      if (!latest) {
        return;
      }

      const pendingTargets = matching.filter(
        (target) =>
          latest.time >= target.started_at_ms - timeframeMs(active.timeframe) &&
          (lastQueued[target.experiment_id] ?? 0) < latest.time,
      );
      const advisoryTargets=matching.filter(target=>target.lifecycle_state==='CERTIFIED');
      const readAdvisory=advisoryTargets.length>0 && now-lastAdvisoryFetch>=15000;
      if (pendingTargets.length === 0 && !readAdvisory) return;


      let snapshot = await captureActiveChartLabSnapshot(
        workspace,
        Date.now(),
        async () => instrumentID,
      );
      const needsPineContract = snapshot.indicators.some(
        (indicator) =>
          indicator.language === 'pine' &&
          indicator.historical_feature_names.length === 0,
      );
      if (needsPineContract) {
        snapshot = await augmentPineIntelligenceContracts(snapshot, fetchBars);
      }

      if(readAdvisory) {
        lastAdvisoryFetch=now;
        hideAdvisory();
        for(const target of advisoryTargets.slice(0,4)) {
          if(snapshot.indicator_configuration_hash!==target.indicator_configuration_hash || snapshot.feature_schema_version!==target.feature_schema_version) continue;
          const response=await fetch('/qnext/admin/api/index.php?route='+encodeURIComponent('/intelligence-lab/advisory/'+target.experiment_id),
            {credentials:'same-origin',cache:'no-store',signal:AbortSignal.timeout(5000)});
          if(!response.ok) continue;
          const data=await response.json(), item=data?.advisory;
          const current=activeMarket(workspace.getState());
          if(stopped || current?.symbol!==active.symbol || current.timeframe!==active.timeframe) break;
          if(item?.instrument_id!==instrumentID || item.timeframe!==active.timeframe || item.indicator_configuration_hash!==snapshot.indicator_configuration_hash ||
            item.feature_schema_version!==snapshot.feature_schema_version || !['BUY','SELL','NO_TRADE'].includes(item.decision) ||
            !Number.isFinite(item.as_of_time_ms) || item.as_of_time_ms>now || now-item.as_of_time_ms>Math.max(stepMs*8,300000)) continue;
          advisory.textContent='Certified Intelligence · '+item.decision+' · '+new Date(item.as_of_time_ms).toLocaleTimeString()+' · advisory only';
          advisory.hidden=false;
          break;
        }
      }

      const rows = snapshot.feature_rows
        .filter((row) => row.bar_time_ms <= latest.time)
        .slice(-SHADOW_HISTORY_ROWS);
      if (rows.at(-1)?.bar_time_ms !== latest.time) {
        return;
      }

      for (const target of pendingTargets) {
        if (
          snapshot.indicator_configuration_hash !==
            target.indicator_configuration_hash ||
          snapshot.feature_schema_version !== target.feature_schema_version
        ) {
          continue;
        }

        const response = await fetch(
          '/qnext/admin/api/index.php?route=%2Fintelligence-lab%2Fshadow-observation',
          {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
              Accept: 'application/json',
              'Content-Type': 'application/json',
              'X-QNext-Admin-Request': '1',
            },
            body: JSON.stringify({
              experimentId: target.experiment_id,
              indicatorConfigurationHash:
                snapshot.indicator_configuration_hash,
              featureSchemaVersion: snapshot.feature_schema_version,
              barTimeMs: latest.time,
              createdAtMs: Date.now(),
              featureRows: rows,
              currentFeatures: snapshot.current_features,
            }),
          },
        );

        if (response.status === 403) {
          return;
        }
        if (!response.ok) {
          const text = await response.text();
          throw new Error(text || `HTTP ${response.status}`);
        }

        lastQueued[target.experiment_id] = latest.time;
        saveLastQueued(lastQueued);
      }
    } catch {
      // A failed observation will be retried idempotently on the next poll.
    } finally {
      shadowInFlight = false;
      if (!stopped) {
        shadowTimer = setTimeout(tick, SHADOW_POLL_MS);
      }
    }
  };

  void refreshTargets();
  void tick();

  return () => {
    stopped = true;
    advisory.remove();
    if (targetRefreshTimer !== undefined) clearTimeout(targetRefreshTimer);
    if (shadowTimer !== undefined) clearTimeout(shadowTimer);
  };
}

function activeMarket(
  state: unknown,
): { symbol: string; timeframe: string } | null {
  if (!isRecord(state) || !Array.isArray(state.charts) || state.charts.length === 0) {
    return null;
  }
  const activeId = typeof state.activeCellId === 'string' ? state.activeCellId : '';
  const chart =
    state.charts.find(
      (candidate) =>
        isRecord(candidate) && activeId !== '' && candidate.id === activeId,
    ) ?? state.charts[0];
  if (!isRecord(chart)) return null;
  const symbol = typeof chart.symbol === 'string' ? chart.symbol.trim() : '';
  const timeframe =
    typeof chart.timeframe === 'string' ? chart.timeframe.trim() : '';
  return symbol && timeframe ? { symbol, timeframe } : null;
}

function isShadowTarget(value: unknown): value is ShadowTarget {
  if (!isRecord(value)) return false;
  return (
    typeof value.experiment_id === 'string' &&
    typeof value.instrument_id === 'string' &&
    typeof value.timeframe === 'string' &&
    typeof value.indicator_configuration_hash === 'string' &&
    typeof value.feature_schema_version === 'string' &&
    typeof value.horizon_bars === 'number' &&
    typeof value.started_at_ms === 'number'
  );
}

function isRecord(value: unknown): value is Record<string, any> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function loadLastQueued(): Record<string, number> {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    const parsed = raw ? JSON.parse(raw) : {};
    if (!isRecord(parsed)) return {};
    return Object.fromEntries(
      Object.entries(parsed)
        .filter(([, value]) => typeof value === 'number' && Number.isFinite(value))
        .map(([key, value]) => [key, Number(value)]),
    );
  } catch {
    return {};
  }
}

function saveLastQueued(value: Record<string, number>): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(value));
  } catch {
    // Shadow de-duplication is also enforced server-side.
  }
}

function timeframeMs(value: string): number {
  const match = value.trim().match(/^(\d+)(s|m|h|D|W|M)$/);
  if (!match) return 60_000;
  const amount = Number(match[1]);
  const unit = match[2];
  if (unit === 's') return amount * 1_000;
  if (unit === 'm') return amount * 60_000;
  if (unit === 'h') return amount * 3_600_000;
  if (unit === 'D') return amount * 86_400_000;
  if (unit === 'W') return amount * 7 * 86_400_000;
  return amount * 30 * 86_400_000;
}

