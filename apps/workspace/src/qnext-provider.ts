import { normalizeCatalog, resolveCatalogInstrument, type CatalogInstrument } from './symbol-catalog';
import { liveWSSDispatchLatency, observeNextFrameOpportunity } from './live-latency';
import { recordBrowserReceipt } from '../../shared/browser-receipt';

import {
  CORE_GROUP_ID, CORE_GROUP_LABEL, OKX_GOLD_GROUP_ID, OKX_GOLD_GROUP_LABEL, NSE_MINUTE_GROUP_ID,
  NSE_MINUTE_GROUP_LABEL, DIRECT_GROUP_ID, DIRECT_GROUP_LABEL, orderVisibleSymbols, symbolSection,
} from './symbol-sections';

export interface QNextProviderOptions {
  apiBase?: string;
  streamUrl?: string;
  readScope?: ReturnType<typeof createQNextReadScope>;
  historicalOnly?: boolean;
  fetchImpl?: typeof fetch;
  webSocketFactory?: (url: string) => WebSocketLike;
  reconnectDelayMs?: number;
  pollIntervalMs?: number;
  /** Optional passive observer; does not affect delivery or stream timing. */
  onDeliveredBar?: (ticker: string, timeframe: string, bar: QNextBar) => void;
  onHistoryBar?: (ticker: string, timeframe: string, bar: QNextBar) => void;
}

export interface QNextRange {
  from?: number;
  to?: number;
  limit?: number;
  session?: string;
}

export interface QNextBar {
  time: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume?: number;
  volume_source?: string;
  volume_status?: 'OBSERVED' | 'UNKNOWN' | string;
  // Allows a delayed finalized volume correction to replace a recent bar.
  revision?: number;
}

export interface QNextCanonicalBar extends QNextBar {
  final: boolean;
  quality: string;
  revision?: number;
  authority_provider?: string;
}

export interface QNextTransportSnapshot {
  mode: 'idle' | 'connecting' | 'wss' | 'rest_fallback';
  sockets: number;
  streams: number;
  consumers: number;
  polling_streams: number;
}

type QNextSymbol = CatalogInstrument;

interface SymbolsPayload {
  symbols: QNextSymbol[];
}

interface BarsPayload {
  bars: Array<QNextBar & {
    final?: boolean;
    revision?: number;
    quality?: string;
    authority_provider?: string;
  }>;
}

type BarsResponse = { ok: true; payload: BarsPayload } | { ok: false; status: number };

// Explicitly shared only within one workspace and one auth/fetch context.
// No completed candle data is retained and each consumer normalizes its own copy.
export function createQNextReadScope() {
  return {history: new Map<string, Promise<BarsResponse>>(), symbols: new Map<string, Promise<QNextSymbol[]>>(), calendars: new Map<string, Promise<CalendarPayload>>(), historyRevision: 0, correctionRevision: 0, correctionFloor: 0, correctionKeys: new Map<string, number>(), correctionListeners: new Set<() => void>()};
}

// Canonical identity keeps Pine aliases (60/60m/1h, bare/qualified
// instrument names) on the same correction lane.
export function correctionKey(instrumentID: string, timeframe: string): string {
  return JSON.stringify([instrumentID.trim().toUpperCase(), normalizeHistoryTimeframe(timeframe)]);
}

export function hasScopedCorrection(scope: ReturnType<typeof createQNextReadScope>,
  keys: ReadonlySet<string>, since: number): boolean {
  // Eviction means exact negative evidence is no longer available.
  if (scope.correctionFloor > since) return true;
  // A corrected canonical child can alter another timeframe of the same
  // instrument. Only exclude a correction from a different instrument.
  const instruments = new Set([...keys].map(key => JSON.parse(key)[0]));
  for (const [key, epoch] of scope.correctionKeys) {
    if (epoch > since && instruments.has(JSON.parse(key)[0])) return true;
  }
  return false;
}

interface CalendarPayload {
  calendar_id: string;
  version: string;
  timezone: string;
  session: string;
  windows: Array<[number, number]>;
}

interface StreamMessage {
  op?: string;
  stream_id?: string;
  seq?: number;
  symbol?: string;
  timeframe?: string;
  bar?: QNextBar;
}

interface WebSocketLike {
  readyState: number;
  onopen: ((event: Event) => void) | null;
  onmessage: ((event: MessageEvent) => void) | null;
  onclose: ((event: CloseEvent) => void) | null;
  onerror: ((event: Event) => void) | null;
  send(data: string): void;
  close(): void;
}

interface SharedBarSubscription {
  key: string;
  ticker: string;
  instrumentID: string;
  timeframe: string;
  callbacks: Set<(bar: QNextBar) => void>;
  streamID: string;
  lastSeq: number;
  resuming: boolean;
  needsSnapshot: boolean;
  healing: boolean;
  polling: boolean;
  pollFailures: number;
  pollGeneration: number;
  pollRequest?: Promise<QNextBar[]>;
  lastPollSignature: string;
  latestDeliveredTime?: number;
  latestDeliveredRevision?: number;
  historicalRevisions?: Map<number, number>;
  pollTimer?: ReturnType<typeof setTimeout>;
}

const WS_OPEN = 1;
// Positive revisions only; ordinary uncorrected history uses no map. Bound
// retained correction evidence per shared stream, including across reconnects.
const MAX_HISTORICAL_REVISIONS = 512;

export class QNextProvider {
  private readonly apiBase: string;
  private readonly explicitStreamUrl?: string;
  private readonly fetchImpl: typeof fetch;
  private readonly webSocketFactory: (url: string) => WebSocketLike;
  private readonly reconnectDelayMs: number;
  private readonly pollIntervalMs: number;
  private readonly onDeliveredBar?: QNextProviderOptions['onDeliveredBar'];
  private readonly onHistoryBar?: QNextProviderOptions['onHistoryBar'];
  private symbolsPromise?: Promise<QNextSymbol[]>;
  private catalogPromise?: Promise<ReturnType<typeof normalizeCatalog>>;
  // In-flight only, scoped to this provider (and its fetch/auth context).
  private readonly readScope: ReturnType<typeof createQNextReadScope>;
  private readonly historyRequests: Map<string, Promise<BarsResponse>>;
  private readonly symbolRequests: Map<string, Promise<QNextSymbol[]>>;
  private readonly calendarRequests: Map<string, Promise<CalendarPayload>>;
  private readonly historicalOnly: boolean;

  private socket?: WebSocketLike;
  private socketConnected = false;
  private reconnectTimer?: ReturnType<typeof setTimeout>;
  private reconnectFailures = 0;
  private socketOpenedAt = 0;
  private readonly subscriptions = new Map<string, SharedBarSubscription>();
  private readonly streamToKey = new Map<string, string>();
  private readonly pendingUnsubscribes = new Set<string>();

  constructor(options: QNextProviderOptions = {}) {
    this.apiBase = (options.apiBase ?? '').replace(/\/+$/, '');
    this.explicitStreamUrl = options.streamUrl;
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.webSocketFactory =
      options.webSocketFactory ??
      ((url: string) => new WebSocket(url) as unknown as WebSocketLike);
    this.reconnectDelayMs = options.reconnectDelayMs ?? 1_000;
    this.pollIntervalMs = options.pollIntervalMs ?? 250;
    this.onDeliveredBar = options.onDeliveredBar;
    this.onHistoryBar = options.onHistoryBar;
    const scope = options.readScope ?? createQNextReadScope();
    this.readScope = scope;
    this.historyRequests = scope.history;
    this.symbolRequests = scope.symbols;
    this.calendarRequests = scope.calendars;
    this.historicalOnly = options.historicalOnly === true;
  }

  async resolveInstrumentID(ticker: string): Promise<string> {
    return (await this.resolveInstrument(ticker)).instrument_id;
  }

  async getCaliReadings(ticker: string, timeframe: string, signal: AbortSignal): Promise<unknown> {
    const instrument = await this.resolveInstrument(ticker);
    const query = new URLSearchParams({ instrument_id: instrument.instrument_id, timeframe: normalizeHistoryTimeframe(timeframe) });
    const response = await this.fetchImpl(this.endpoint(`/api/v1/calicells/?${query}`), { signal, cache: 'no-store' });
    if (!response.ok) throw new Error('CaliCells readings unavailable');
    return response.json();
  }

  async getCapturedOrderFlow(ticker: string, from: number, to: number, step: number, signal: AbortSignal): Promise<unknown> {
    const instrument = await this.resolveInstrument(ticker);
    const query = new URLSearchParams({ instrument_id: instrument.instrument_id, from_ms: String(from), to_ms: String(to), step_ms: String(step) });
    const response = await this.fetchImpl(this.endpoint(`/api/v1/orderflow/?${query}`), { signal, cache: 'no-store' });
    if (!response.ok) throw new Error('Captured order flow unavailable');
    return response.json();
  }

  async listCatalog() {
    if (!this.catalogPromise) {
      this.catalogPromise = this.loadSymbols().then(normalizeCatalog).catch(error => {
        this.catalogPromise = undefined;
        throw error;
      });
    }
    return this.catalogPromise;
  }

  async listSymbols() {
    const available = orderVisibleSymbols(await this.loadSymbols());
    // Vela's native picker folds members beneath a root descriptor
    // (ticker === group). These roots are UI labels, not broker instruments:
    // resolveInstrument always resolves against the original API catalog.
    const result: Array<{
      ticker: string; description: string; type: string; prefix: string;
      group: string; default?: boolean;
    }> = [];

    const counts = new Map<string, number>();
    for (const item of available) {
      const key = item.ticker.toUpperCase();
      counts.set(key, (counts.get(key) ?? 0) + 1);
    }
    for (const section of ['core', 'nse_1m', 'okx_gold', 'direct'] as const) {
      const matches = available.filter((item) => symbolSection(item) === section);
      if (matches.length === 0) continue;
      const group = section === 'core' ? CORE_GROUP_ID : section === 'nse_1m' ? NSE_MINUTE_GROUP_ID : section === 'okx_gold' ? OKX_GOLD_GROUP_ID : DIRECT_GROUP_ID;
      const label = section === 'core' ? CORE_GROUP_LABEL : section === 'nse_1m' ? NSE_MINUTE_GROUP_LABEL : section === 'okx_gold' ? OKX_GOLD_GROUP_LABEL : DIRECT_GROUP_LABEL;
      result.push({
        ticker: group,
        description: label,
        type: 'root',
        prefix: 'QNEXT',
        group,
      });
      for (const [index, item] of matches.entries()) {
        result.push({
          ticker: (counts.get(item.ticker.toUpperCase()) ?? 0) > 1 ? item.instrument_id : item.ticker,
          description: section === 'nse_1m'
            ? `${item.description} · 1m historical refresh` : item.description,
          type: item.type,
          prefix: item.prefix,
          group,
          ...(index === 0 ? { default: true } : {}),
        });
      }
    }
    return result;
  }

  async getBars(
    ticker: string,
    timeframe: string,
    range: QNextRange = {},
    observeHistory = true,
  ): Promise<QNextBar[]> {
    const requestedTimeframe = timeframe;
    timeframe = normalizeHistoryTimeframe(timeframe);
    const instrument = await this.resolveInstrument(ticker);
    const to = range.to ?? Date.now();
    const limit = range.limit ?? 500;
    const from =
      range.from ??
      to - defaultHistoryLookbackMs(timeframe, Math.max(limit, 1));

    const query = new URLSearchParams({
      instrument_id: instrument.instrument_id,
      timeframe,
      from_ms: String(from),
      to_ms: String(to),
      ...(limit > 0 ? { limit: String(Math.min(limit, 5000)) } : {}),
    });

    const response = await this.fetchBarsResponse(this.endpoint(`/api/v1/bars/?${query.toString()}`));
    if (!response.ok) {
      throw new Error(`QNext bars request failed: HTTP ${response.status}`);
    }

    const payload = response.payload;
    const bars = normalizeBars(payload.bars ?? []);
    // A history merge can revise any previously closed bar. This is only an
    // invalidation hint; the engine compares its actual chart snapshot.
    if (bars.length) this.readScope.historyRevision++;
    const latest = bars.at(-1);
    // Seed the tab from current history only; older pan requests cannot set its quote.
    if (observeHistory && latest && (range.to === undefined || to >= Date.now() - 60_000)) {
      try { this.onHistoryBar?.(ticker, requestedTimeframe, latest); } catch { /* passive UI */ }
    }
    return limit > 0 && bars.length > limit ? bars.slice(-limit) : bars;
  }

  async getCanonicalBars(
    ticker: string,
    timeframe: string,
    range: QNextRange = {},
  ): Promise<QNextCanonicalBar[]> {
    timeframe = normalizeHistoryTimeframe(timeframe);
    const instrument = await this.resolveInstrument(ticker);
    const to = range.to ?? Date.now();
    const limit = range.limit ?? 500;
    const from =
      range.from ??
      to - defaultHistoryLookbackMs(timeframe, Math.max(limit, 1));

    const query = new URLSearchParams({
      instrument_id: instrument.instrument_id,
      timeframe,
      from_ms: String(from),
      to_ms: String(to),
      ...(limit > 0 ? { limit: String(Math.min(limit, 5000)) } : {}),
    });

    const response = await this.fetchBarsResponse(this.endpoint(`/api/v1/bars/?${query.toString()}`));
    if (!response.ok) {
      throw new Error(`QNext canonical bars request failed: HTTP ${response.status}`);
    }

    const bars = normalizeOrderedBars(response.payload.bars ?? [], normalizeCanonicalBar);
    return limit > 0 && bars.length > limit ? bars.slice(-limit) : bars;
  }

  private fetchBarsResponse(url: string): Promise<BarsResponse> {
    const pending = this.historyRequests.get(url);
    if (pending) return pending;
    // Defer fetch into the promise so even synchronous failures clear the
    // entry. Each consumer normalizes its own bars; no mutable output is shared.
    const request = Promise.resolve().then(async (): Promise<BarsResponse> => {
      const response = await this.fetchImpl(url);
      if (!response.ok) return { ok: false, status: response.status };
      return { ok: true, payload: (await response.json()) as BarsPayload };
    }).finally(() => {
      this.historyRequests.delete(url);
    });
    this.historyRequests.set(url, request);
    return request;
  }

  async getCalendar(
    ticker: string,
    range: QNextRange = {},
  ): Promise<Array<[number, number]>> {
    const instrument = await this.resolveInstrument(ticker);
    const to = range.to ?? Date.now();
    const from =
      range.from ??
      to - 32 * 24 * 60 * 60 * 1_000;

    const query = new URLSearchParams({
      instrument_id: instrument.instrument_id,
      from_ms: String(from),
      to_ms: String(to),
      session: normalizeSession(range.session),
    });

    const url = this.endpoint(`/api/v1/calendar/?${query.toString()}`);
    let pending = this.calendarRequests.get(url);
    if (!pending) {
      pending = Promise.resolve().then(async () => {
        const response = await this.fetchImpl(url);
        if (!response.ok) throw new Error(`QNext calendar request failed: HTTP ${response.status}`);
        return await response.json() as CalendarPayload;
      }).finally(() => { this.calendarRequests.delete(url); });
      this.calendarRequests.set(url, pending);
    }
    const payload = await pending;
    return (payload.windows ?? []).map(([start,end]): [number,number] => [start,end]).sort((a,b) => a[0]-b[0]);
  }

  subscribe(
    ticker: string,
    timeframe: string,
    onBar: (bar: QNextBar) => void,
    _options?: { session?: string },
  ): () => void {
    if (this.historicalOnly) return () => {};
    timeframe = normalizeHistoryTimeframe(timeframe);
    let cancelled = false;
    let attached: SharedBarSubscription | undefined;

    void this.resolveInstrument(ticker)
      .then((instrument) => {
        if (cancelled) {
          return;
        }

        const key = subscriptionKey(instrument.instrument_id, timeframe);
        let subscription = this.subscriptions.get(key);
        if (!subscription) {
          subscription = {
            key,
            ticker,
            instrumentID: instrument.instrument_id,
            timeframe,
            callbacks: new Set(),
            streamID: '',
            lastSeq: 0,
            resuming: false,
            needsSnapshot: false,
            healing: false,
            polling: false,
            pollFailures: 0,
            pollGeneration: 0,
            lastPollSignature: '',
          };
          this.subscriptions.set(key, subscription);
        }

        subscription.callbacks.add(onBar);
        attached = subscription;

        if (this.socketConnected) {
          if (!subscription.streamID) {
            this.freshSubscribe(subscription);
          }
          return;
        }
        this.connectSharedSocket();
      })
      .catch((error: unknown) => {
        console.error('QNext live subscription failed', error);
      });

    return () => {
      cancelled = true;
      if (!attached) {
        return;
      }

      attached.callbacks.delete(onBar);
      if (attached.callbacks.size > 0) {
        return;
      }

      this.stopPolling(attached);
      if (attached.streamID) {
        this.send({ op: 'unsubscribe', stream_id: attached.streamID });
        this.streamToKey.delete(attached.streamID);
      } else if (this.socketConnected) {
        // Subscribe is in flight. The server does not yet know our stream ID,
        // so unsubscribe as soon as the acknowledgement identifies it.
        this.pendingUnsubscribes.add(attached.key);
      }
      this.subscriptions.delete(attached.key);
      this.closeSharedSocketIfIdle();
    };
  }

  transportSnapshot(): QNextTransportSnapshot {
    const streams = this.subscriptions.size;
    const consumers = [...this.subscriptions.values()].reduce(
      (total, subscription) => total + subscription.callbacks.size,
      0,
    );
    const pollingStreams = [...this.subscriptions.values()].filter(
      (subscription) => subscription.polling,
    ).length;

    const mode: QNextTransportSnapshot['mode'] =
      streams === 0
        ? 'idle'
        : this.socketConnected
          ? 'wss'
          : this.socket
            ? 'connecting'
            : 'rest_fallback';

    return {
      mode,
      sockets: this.socket ? 1 : 0,
      streams,
      consumers,
      polling_streams: pollingStreams,
    };
  }

  /** Read existing transport state for this market, never create a stream. */
  tabFeed(ticker: string, timeframe: string): 'live' | 'fallback' | 'connecting' | 'disconnected' | 'idle' {
    const sub = [...this.subscriptions.values()].find(s =>
      (s.ticker.toUpperCase() === ticker.toUpperCase() || s.instrumentID.toUpperCase() === ticker.toUpperCase()) &&
      normalizeHistoryTimeframe(s.timeframe) === normalizeHistoryTimeframe(timeframe));
    if (!sub) return 'idle';
    if (sub.polling) return sub.pollFailures > 0 ? 'disconnected' : 'fallback';
    return this.socketConnected && sub.streamID && !sub.needsSnapshot ? 'live' : 'connecting';
  }

  private connectSharedSocket(): void {
    if (this.socket || this.subscriptions.size === 0) {
      return;
    }

    let socket: WebSocketLike;
    try {
      socket = this.webSocketFactory(this.streamURL());
    } catch (error) {
      console.warn('QNext WebSocket unavailable; falling back to REST polling', error);
      this.startPollingAll();
      this.scheduleReconnect();
      return;
    }

    this.socket = socket;
    this.socketConnected = false;

    socket.onopen = () => {
      if (this.socket !== socket) {
        return;
      }
      this.socketConnected = true;
      this.socketOpenedAt = Date.now();
      this.clearReconnectTimer();
      for (const subscription of this.subscriptions.values()) {
        this.stopPolling(subscription);
        if (subscription.needsSnapshot) {
          void this.healAndSubscribe(subscription);
        } else if (subscription.streamID) {
          subscription.resuming = true;
          this.send({
            op: 'resume',
            stream_id: subscription.streamID,
            after_seq: subscription.lastSeq,
          });
        } else {
          this.freshSubscribe(subscription);
        }
      }
    };

    socket.onmessage = (event) => {
      if (this.socket !== socket || typeof event.data !== 'string') {
        return;
      }

      const sample = liveWSSDispatchLatency.shouldSample();
      const started = sample ? performance.now() : 0;
      let message: StreamMessage;
      try {
        message = JSON.parse(event.data) as StreamMessage;
      } catch {
        return;
      }
      this.handleStreamMessage(message);
      if (sample && message.op === 'update') {
        liveWSSDispatchLatency.observe(performance.now() - started);
        observeNextFrameOpportunity(started);
      }
    };

    socket.onerror = () => {
      if (this.socket === socket) {
        socket.close();
      }
    };

    socket.onclose = () => {
      if (this.socket !== socket) {
        return;
      }
      if (this.socketConnected && Date.now() - this.socketOpenedAt >= 30_000) this.reconnectFailures = 0;
      this.socket = undefined;
      this.socketConnected = false;
      this.pendingUnsubscribes.clear();
      if (this.subscriptions.size === 0) {
        return;
      }
      this.startPollingAll();
      this.scheduleReconnect();
    };
  }

  private handleStreamMessage(message: StreamMessage): void {
    switch (message.op) {
      case 'subscribed': {
        let subscription: SharedBarSubscription | undefined;
        if (message.symbol && message.timeframe) {
          subscription = this.subscriptions.get(
            subscriptionKey(message.symbol, message.timeframe),
          );
        }
        if (!subscription && message.stream_id) {
          const key = this.streamToKey.get(message.stream_id);
          if (key) {
            subscription = this.subscriptions.get(key);
          }
        }
        if (!subscription && !message.symbol && !message.timeframe) {
          const unbound = [...this.subscriptions.values()].filter(
            (candidate) => !candidate.streamID,
          );
          if (unbound.length === 1) {
            subscription = unbound[0];
          }
        }
        if (!subscription || !message.stream_id) {
          if (message.stream_id && message.symbol && message.timeframe) {
            const key = subscriptionKey(message.symbol, message.timeframe);
            if (this.pendingUnsubscribes.delete(key)) {
              this.send({ op: 'unsubscribe', stream_id: message.stream_id });
            }
          }
          return;
        }
        this.pendingUnsubscribes.delete(subscription.key);

        if (subscription.streamID && subscription.streamID !== message.stream_id) {
          this.streamToKey.delete(subscription.streamID);
        }
        subscription.streamID = message.stream_id;
        this.streamToKey.set(message.stream_id, subscription.key);
        // A resume acknowledgement reports the broker's current sequence before
        // replay events are sent. Do not advance lastSeq here or the replayed
        // events will be rejected as stale and the chart will keep a gap until
        // a full REST refresh.
        if (typeof message.seq === 'number' && !subscription.resuming) {
          subscription.lastSeq = Math.max(subscription.lastSeq, message.seq);
        }
        subscription.resuming = false;
        subscription.needsSnapshot = false;
        this.stopPolling(subscription);
        return;
      }

      case 'update': {
        if (!message.stream_id || !message.bar || typeof message.seq !== 'number') {
          return;
        }
        const key = this.streamToKey.get(message.stream_id);
        const subscription = key ? this.subscriptions.get(key) : undefined;
        if (!subscription || message.seq <= subscription.lastSeq) {
          return;
        }
        subscription.lastSeq = message.seq;
        const started = performance.now();
        const bar = normalizeBar(message.bar);
        this.deliver(subscription, bar, started);
        return;
      }

      case 'resync_required': {
        if (!message.stream_id) {
          return;
        }
        const key = this.streamToKey.get(message.stream_id);
        const subscription = key ? this.subscriptions.get(key) : undefined;
        if (!subscription) {
          return;
        }
        subscription.needsSnapshot = true;
        void this.healAndSubscribe(subscription);
        return;
      }
    }
  }

  private freshSubscribe(subscription: SharedBarSubscription): void {
    subscription.resuming = false;
    this.send({
      op: 'subscribe',
      channel: 'bars',
      symbol: subscription.instrumentID,
      timeframe: subscription.timeframe,
    });
  }

  private async healAndSubscribe(subscription: SharedBarSubscription): Promise<void> {
    if (subscription.healing || subscription.callbacks.size === 0) {
      return;
    }
    subscription.healing = true;
    subscription.needsSnapshot = true;

    try {
      const snapshot = await this.getBars(subscription.ticker, subscription.timeframe, {
        limit: 500,
      }, false);
      if (this.subscriptions.get(subscription.key) !== subscription) {
        return;
      }
      for (const bar of snapshot) {
        this.deliver(subscription, bar);
      }

      if (subscription.streamID) {
        this.streamToKey.delete(subscription.streamID);
      }
      subscription.streamID = '';
      subscription.lastSeq = 0;
      subscription.needsSnapshot = false;
      this.stopPolling(subscription);
      if (this.socketConnected) {
        this.freshSubscribe(subscription);
      }
    } catch (error) {
      if (this.subscriptions.get(subscription.key) === subscription) {
        console.error('QNext stream resync snapshot failed', error);
        this.startPolling(subscription);
      }
    } finally {
      subscription.healing = false;
    }
  }

  private deliver(subscription: SharedBarSubscription, bar: QNextBar, receivedAt?: number): void {
    const latestTime = subscription.latestDeliveredTime;
    const revision = barRevision(bar);
    // Protect both the live tail and remembered historical corrections from
    // lower-revision replay or REST fallback. Equal revisions remain eligible
    // for forming updates and legacy payloads; unseen old bars remain usable.
    if (bar.time === latestTime && revision < (subscription.latestDeliveredRevision ?? 0)) return;
    if (latestTime !== undefined && bar.time < latestTime) {
      if (revision < (subscription.historicalRevisions?.get(bar.time) ?? 0)) return;
      this.rememberHistoricalRevision(subscription, bar.time, revision);
    } else if (latestTime !== undefined && bar.time > latestTime) {
      this.rememberHistoricalRevision(subscription, latestTime, subscription.latestDeliveredRevision ?? 0);
    }
    if (latestTime === undefined || bar.time < latestTime || revision > 0) {
      this.readScope.historyRevision++;
    }
    // Keep correction notifications independent of ordinary REST reads.
    // Publish before callbacks so the Pine wrapper can observe the change.
    if (revision > 0 || (latestTime !== undefined && bar.time < latestTime)) {
      const scope = this.readScope;
      const epoch = ++scope.correctionRevision;
      const key = correctionKey(subscription.instrumentID, subscription.timeframe);
      scope.correctionKeys.delete(key);
      scope.correctionKeys.set(key, epoch);
      if (scope.correctionKeys.size > 512) {
        const oldest = scope.correctionKeys.entries().next();
        if (!oldest.done) {
          scope.correctionFloor = Math.max(scope.correctionFloor, oldest.value[1]);
          scope.correctionKeys.delete(oldest.value[0]);
        }
      }
    }
    if (revision > 0 || (latestTime !== undefined && bar.time < latestTime)) {
      // Notify after the synchronous provider delivery stack has settled.
      // Listeners coalesce their own refresh and are removed on session stop.
      for (const listener of this.readScope.correctionListeners) {
        try { listener(); } catch { /* passive invalidation */ }
      }
    }
    if (latestTime === undefined || bar.time >= latestTime) {
      subscription.latestDeliveredTime = bar.time;
      subscription.latestDeliveredRevision = revision;
    }
    try {
      this.onDeliveredBar?.(subscription.ticker, subscription.timeframe, bar);
    } catch (error) {
      // Diagnostics cannot interrupt live price delivery.
      console.warn('QNext passive bar observer failed', error);
    }
    for (const callback of subscription.callbacks) {
      callback(bar);
    }
    if (receivedAt !== undefined && subscription.callbacks.size) recordBrowserReceipt(subscription.instrumentID, subscription.timeframe, bar.time, receivedAt);
  }

  private rememberHistoricalRevision(subscription: SharedBarSubscription, time: number, revision: number): void {
    if (revision === 0) return;
    const revisions = subscription.historicalRevisions ??= new Map<number, number>();
    // Refresh insertion order on accepted corrections; evict the least
    // recently observed correction, never the active tail (tracked separately).
    revisions.delete(time);
    revisions.set(time, revision);
    if (revisions.size > MAX_HISTORICAL_REVISIONS) {
      const oldest = revisions.keys().next();
      if (!oldest.done) revisions.delete(oldest.value);
    }
  }

  private startPollingAll(): void {
    for (const subscription of this.subscriptions.values()) {
      this.startPolling(subscription);
    }
  }

  private startPolling(subscription: SharedBarSubscription): void {
    if (subscription.polling || subscription.callbacks.size === 0) {
      return;
    }
    subscription.polling = true;
    subscription.pollFailures = 0;
    subscription.lastPollSignature = '';
    const generation = ++subscription.pollGeneration;
    const active = () => subscription.polling &&
      subscription.pollGeneration === generation &&
      this.subscriptions.get(subscription.key) === subscription;

    const poll = async () => {
      if (!active()) return;
      subscription.pollTimer = undefined;
      try {
        // A quick WSS reconnect/disconnect can restart fallback while the old
        // request is still pending. Wait for it, but never deliver its result.
        const previous = subscription.pollRequest;
        if (previous) {
          try { await previous; } catch { /* obsolete generation */ }
          if (!active()) return;
        }
        const to = Date.now();
        const request = this.getBars(subscription.ticker, subscription.timeframe, {
          from: to - livePollingLookbackMs(subscription.timeframe, 2),
          to,
          limit: 2,
        }, false);
        subscription.pollRequest = request;
        let bars: QNextBar[];
        try {
          bars = await request;
        } finally {
          if (subscription.pollRequest === request) subscription.pollRequest = undefined;
        }
        if (!active()) return;
        subscription.pollFailures = 0;
        const latest = bars.at(-1);
        if (latest) {
          const signature = [
            latest.time,
            latest.open,
            latest.high,
            latest.low,
            latest.close,
            latest.volume ?? '',
            latest.revision ?? '',
            latest.volume_source ?? '',
            latest.volume_status ?? '',
          ].join(':');
          if (signature !== subscription.lastPollSignature) {
            subscription.lastPollSignature = signature;
            this.deliver(subscription, latest);
          }
        }
        if (active() && this.socketConnected && subscription.needsSnapshot) {
          void this.healAndSubscribe(subscription);
        }
      } catch (error) {
        if (!active()) return;
        subscription.pollFailures += 1;
        if (subscription.pollFailures === 1 || subscription.pollFailures % 5 === 0) {
          console.error('QNext live polling failed', error);
        }
      } finally {
        if (active()) {
          const retryDelay =
            subscription.pollFailures === 0
              ? this.pollIntervalMs
              : Math.min(
                  10_000,
                  Math.max(
                    1_000,
                    this.pollIntervalMs *
                      2 ** Math.min(subscription.pollFailures, 6),
                  ),
                );
          subscription.pollTimer = setTimeout(poll, retryDelay);
        }
      }
    };

    void poll();
  }

  private stopPolling(subscription: SharedBarSubscription): void {
    subscription.polling = false;
    subscription.pollGeneration += 1;
    subscription.pollFailures = 0;
    if (subscription.pollTimer !== undefined) {
      clearTimeout(subscription.pollTimer);
      subscription.pollTimer = undefined;
    }
  }

  private scheduleReconnect(): void {
    if (this.reconnectTimer !== undefined || this.subscriptions.size === 0) {
      return;
    }
    const cap = Math.max(this.reconnectDelayMs, 30_000);
    const delay = Math.min(cap, this.reconnectDelayMs * 2 ** Math.min(this.reconnectFailures++, 10));
    // Equal jitter spreads reconnects; a short-lived connection does not reset the backoff.
    const jittered = Math.max(1, Math.round(delay * (0.5 + Math.random() * 0.5)));
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = undefined;
      this.connectSharedSocket();
    }, jittered);
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== undefined) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = undefined;
    }
  }

  private closeSharedSocketIfIdle(): void {
    if (this.subscriptions.size !== 0) {
      return;
    }
    this.clearReconnectTimer();
    this.reconnectFailures = 0;
    const socket = this.socket;
    this.socket = undefined;
    this.socketConnected = false;
    this.pendingUnsubscribes.clear();
    socket?.close();
  }

  private send(message: Record<string, unknown>): void {
    if (this.socketConnected && this.socket?.readyState === WS_OPEN) {
      this.socket.send(JSON.stringify(message));
    }
  }

  private endpoint(path: string): string {
    return `${this.apiBase}${path}`;
  }

  private streamURL(): string {
    if (this.explicitStreamUrl) {
      return this.explicitStreamUrl;
    }

    const fallbackBase =
      typeof globalThis.location !== 'undefined'
        ? globalThis.location.href
        : 'http://127.0.0.1/';
    const url = new URL(this.endpoint('/api/v1/stream'), fallbackBase);
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
    return url.toString();
  }

  private async loadSymbols(): Promise<QNextSymbol[]> {
    if (!this.symbolsPromise) {
      const url = this.endpoint('/api/v1/symbols/');
      let request = this.symbolRequests.get(url);
      if (!request) {
        request = Promise.resolve().then(() => this.fetchImpl(url))
        .then(async (response) => {
          if (!response.ok) {
            throw new Error(
              `QNext symbols request failed: HTTP ${response.status}`,
            );
          }
          const payload = (await response.json()) as SymbolsPayload;
          return payload.symbols ?? [];
        })
        .finally(() => { this.symbolRequests.delete(url); });
        this.symbolRequests.set(url, request);
      }
      this.symbolsPromise = request.catch(error => { this.symbolsPromise = undefined; throw error; });
    }
    return this.symbolsPromise;
  }

  private async resolveInstrument(ticker: string): Promise<QNextSymbol> {
    return resolveCatalogInstrument(await this.loadSymbols(), ticker);
  }
}

// Revisions are unsigned canonical counters. Missing/invalid legacy
// metadata must not outrank a verified newer revision.
export function barRevision(bar: Pick<QNextBar, 'revision'>): number {
  const value = bar.revision;
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 && value <= 0xffffffff ? value : 0;
}

export function normalizeBars(bars: QNextBar[]): QNextBar[] {
  return normalizeOrderedBars(bars, normalizeBar);
}

function normalizeOrderedBars<Input, Output extends QNextBar>(
  bars: Input[], normalize: (bar: Input) => Output,
): Output[] {
  const ordered: Output[] = [];
  let byTime: Map<number, Output> | undefined;
  for (const raw of bars) {
    const bar = normalize(raw);
    if (!Number.isFinite(bar.time) || !Number.isFinite(bar.open) ||
        !Number.isFinite(bar.high) || !Number.isFinite(bar.low) || !Number.isFinite(bar.close)) continue;
    if (byTime) {
      const prior = byTime.get(bar.time);
      if (!prior || barRevision(bar) >= barRevision(prior)) byTime.set(bar.time, bar);
      continue;
    }
    const last = ordered.at(-1);
    if (!last || bar.time > last.time) ordered.push(bar);
    else if (bar.time === last.time) {
      if (barRevision(bar) >= barRevision(last)) ordered[ordered.length - 1] = bar;
    }
    else {
      // Rare out-of-order corrections use highest-revision-wins, with
      // later payloads winning equal revisions as on the ordered path.
      byTime = new Map(ordered.map(item => [item.time, item]));
      ordered.length = 0;
      const prior = byTime.get(bar.time);
      if (!prior || barRevision(bar) >= barRevision(prior)) byTime.set(bar.time, bar);
    }
  }
  return byTime ? [...byTime.values()].sort((a, b) => a.time - b.time) : ordered;
}

function normalizeCanonicalBar(
  bar: QNextBar & {
    final?: boolean;
    revision?: number;
    quality?: string;
    authority_provider?: string;
  },
): QNextCanonicalBar {
  // normalizeBar creates a fresh owned object. Extend it directly rather
  // than allocating a second copy of every canonical candle.
  const normalized = normalizeBar(bar) as QNextCanonicalBar;
  normalized.final = bar.final === true;
  normalized.quality = typeof bar.quality === 'string' ? bar.quality.trim().toUpperCase() : '';
  if (typeof bar.authority_provider === 'string') normalized.authority_provider = bar.authority_provider;
  return normalized;
}

function normalizeBar(bar: QNextBar): QNextBar {
  return {
    time: Number(bar.time),
    open: Number(bar.open),
    high: Number(bar.high),
    low: Number(bar.low),
    close: Number(bar.close),
    ...(bar.volume === undefined ? {} : { volume: Number(bar.volume) }),
    ...(typeof bar.volume_source === 'string' ? { volume_source: bar.volume_source } : {}),
    ...(typeof bar.volume_status === 'string' ? { volume_status: bar.volume_status } : {}),
    ...(bar.revision === undefined ? {} : { revision: Number(bar.revision) }),
  };
}

function subscriptionKey(instrumentID: string, timeframe: string): string {
  return `${instrumentID.trim().toUpperCase()}|${timeframe.trim()}`;
}

// Pine secondary requests use bare minutes and upper-case seconds/calendar units.
// Normalize at both history and live boundaries so aliases share one stream.
function normalizeHistoryTimeframe(timeframe: string): string {
  const value = timeframe.trim();
  if (/^[1-9]\d*$/.test(value)) {
    const minutes = Number(value);
    return Number.isSafeInteger(minutes) && minutes % 60 === 0
      ? `${minutes / 60}h`
      : `${value}m`;
  }
  const explicitMinutes = /^([1-9]\d*)m$/.exec(value);
  if (explicitMinutes) {
    const minutes = Number(explicitMinutes[1]);
    if (Number.isSafeInteger(minutes) && minutes % 60 === 0) return `${minutes / 60}h`;
  }
  if (/^\d+[SH]$/.test(value)) return value.toLowerCase();
  if (/^\d*[dDwWM]$/.test(value)) {
    return /^\d/.test(value) ? value.toUpperCase() : `1${value.toUpperCase()}`;
  }
  return value;
}

function defaultHistoryLookbackMs(timeframe: string, limit: number): number {
  const normalized = timeframe.trim();
  const requested = rawHistoryLookbackMs(normalized, limit);
  const day = 86_400_000;
  const unit = normalized.slice(-1);

  // The canonical 1s/5s streams and 15s/30s rollups need session padding. A purely
  // wall-clock lookback can land entirely inside a weekend/holiday and return
  // no seed bars even though valid sub-minute history exists in the store.
  // Keep enough calendar padding to cross normal non-trading gaps while the
  // caller still trims the response to the requested bar count.
  const floor =
    normalized === '1s' || normalized === '5s' || normalized === '15s' || normalized === '30s'
      ? 7 * day
      : 0;

  const cap =
    unit === 's'
      ? 14 * day
      : unit === 'm'
        ? 31 * day
        : unit === 'h'
          ? 90 * day
          : 366 * day;

  return Math.min(Math.max(requested, floor), cap);
}

function livePollingLookbackMs(timeframe: string, limit: number): number {
  // REST fallback runs frequently, so do not apply the multi-day chart-history
  // padding here. Poll only a small recent window for the latest forming bar.
  return rawHistoryLookbackMs(timeframe, limit);
}

function rawHistoryLookbackMs(timeframe: string, limit: number): number {
  return timeframeDurationMs(timeframe) * Math.max(limit, 1) * 8;
}

function timeframeDurationMs(timeframe: string): number {
  const normalized = timeframe.trim();
  const match = normalized.match(/^(\d+)(s|m|h|D|W|M)$/);
  if (!match) {
    throw new Error(`Unsupported QNext timeframe: ${timeframe}`);
  }

  const value = Number(match[1]);
  const unit = match[2];
  const day = 86_400_000;
  const multiplier =
    unit === 's'
      ? 1_000
      : unit === 'm'
        ? 60_000
        : unit === 'h'
          ? 3_600_000
          : unit === 'D'
            ? day
            : unit === 'W'
              ? 7 * day
              : 30 * day;
  return value * multiplier;
}

function normalizeSession(session: string | undefined): 'regular' | 'extended' {
  return session?.toLowerCase() === 'extended' ? 'extended' : 'regular';
}
