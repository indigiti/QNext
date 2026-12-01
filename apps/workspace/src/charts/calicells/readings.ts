import type { SeriesDataEngineHost, SeriesDataEngine } from '@luxalgo/vela/plugin';
import { QNextProvider } from '../../qnext-provider';
import type { CaliReading } from './model';

export interface ResearchReading extends CaliReading {
  direction: 'UP' | 'DOWN';
  sampleCount: number; testSampleCount: number; brier: number; horizonBars: number;
  calibrated: false;
  originOpen: number; originHigh: number; originLow: number; originClose: number;
}
export type ReadingMap = ReadonlyMap<number, ResearchReading>;
export const EMPTY_READINGS: ReadingMap = new Map();
export function parseResearchReadings(value: unknown, now = Date.now()): ReadingMap {
  const v = value as { schema?: string; readings?: unknown[] } | null;
  if (!v || v.schema !== 'QNEXT.CALICELLS.RESEARCH/1' || !Array.isArray(v.readings) || v.readings.length > 400) return EMPTY_READINGS;
  const rows = new Map<number, ResearchReading>();
  for (const raw of v.readings) {
    const r = raw as ResearchReading | null;
    if (!r || !Number.isSafeInteger(r.barTime) || r.barTime <= 0 ||
        !Number.isSafeInteger(r.availableAt) || r.availableAt <= r.barTime || r.availableAt > now ||
        !Number.isFinite(r.expectedReturnPct) || !Number.isFinite(r.reversalProbability) ||
        r.reversalProbability < 0 || r.reversalProbability > 1 ||
        r.calibrated !== false || (r.direction !== 'UP' && r.direction !== 'DOWN') ||
        !Number.isSafeInteger(r.sampleCount) || r.sampleCount < 30 ||
        !Number.isSafeInteger(r.testSampleCount) || r.testSampleCount < 15 ||
        !Number.isFinite(r.brier) || r.brier < 0 || r.brier > 1 ||
        !Number.isSafeInteger(r.horizonBars) || r.horizonBars < 1 || r.horizonBars > 12 ||
        ![r.originOpen, r.originHigh, r.originLow, r.originClose].every(x => Number.isFinite(x) && x > 0) ||
        r.originLow > Math.min(r.originOpen, r.originClose) || r.originHigh < Math.max(r.originOpen, r.originClose)) continue;
    if (!rows.has(r.barTime)) rows.set(r.barTime, r);
  }
  return rows;
}
type Entry<T> = { expiry: number; promise: Promise<T> };
const cache = new WeakMap<QNextProvider, Map<string, Entry<unknown>>>();
// Shared in-flight and short-lived cache for the provider's research requests.
// Hard timeout; a chart switching styles cannot cancel a request another chart uses.
export function sharedRequest<T>(provider: QNextProvider, key: string, ttl: number, load: (signal: AbortSignal) => Promise<T>): Promise<T> {
  let map = cache.get(provider);
  if (!map) { map = new Map(); cache.set(provider, map); }
  const found = map.get(key);
  const now = Date.now();
  if (found && found.expiry > now) return found.promise as Promise<T>;
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 3000);
  const promise = Promise.resolve().then(() => load(controller.signal)).finally(() => clearTimeout(timer));
  map.set(key, { expiry: now + ttl, promise });
  while (map.size > 16) map.delete(map.keys().next().value!);
  return promise;
}
export function fetchResearchReadings(provider: QNextProvider, symbol: string, tf: string): Promise<ReadingMap> {
  return sharedRequest(provider, `cali:${symbol}:${tf}`, 15000, async signal => {
    try { return parseResearchReadings(await provider.getCaliReadings(symbol, tf, signal)); }
    catch { return EMPTY_READINGS; }
  });
}
export function researchStep(tf: string): number {
  const s = tf.trim().toLowerCase();
  const m = /^(\d+)(s|m)?$/.exec(s);
  if (!m) return 0;
  const step = Number(m[1]) * (m[2] === 's' ? 1000 : 60000);
  return [5000, 15000, 30000, 60000, 120000, 180000, 300000].includes(step) ? step : 0;
}
export type ResearchHost = Pick<SeriesDataEngineHost, 'symbol'|'timeframe'|'live'|'data'|'bars'|'pushData'>;
export function createResearchPoll<T>(load: (host: ResearchHost, provider: QNextProvider) => Promise<T>, empty: T, interval: number): SeriesDataEngine {
  let host: ResearchHost | undefined, active = false, generation = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const pause = () => { active = false; generation++; clearTimeout(timer); };
  const refresh = async () => {
    const h = host;
    if (!active || !h || !h.live) return;
    const g = generation;
    try {
      if (typeof document !== 'undefined' && document.hidden) return;
      const provider = h.data.providerInstance('qnext');
      const data = provider instanceof QNextProvider ? await load(h, provider) : empty;
      if (active && g === generation) h.pushData(data);
    } catch {
      if (active && g === generation) h.pushData(empty);
    } finally {
      if (active && g === generation) timer = setTimeout(() => void refresh(), interval);
    }
  };
  return {
    start(h) { host = h; active = true; h.pushData(empty); if (h.live) void refresh(); },
    suspend: pause,
    resume() { if (!active) { active = true; host?.pushData(empty); void refresh(); } },
    stop() { pause(); host?.pushData(empty); host = undefined; },
  };
}
export function createReadingEngine(): SeriesDataEngine {
  return createResearchPoll((h, provider) => fetchResearchReadings(provider, h.symbol, h.timeframe), EMPTY_READINGS, 15000);
}
