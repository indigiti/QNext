import { describe, expect, it, vi } from 'vitest';

import { QNextProvider, normalizeBars } from '../src/qnext-provider';

const symbolsPayload = {
  symbols: [
    {
      instrument_id: 'NSE:NIFTY50',
      ticker: 'NIFTY',
      description: 'Nifty 50',
      type: 'index',
      prefix: 'NSE',
      currency: 'INR',
      timezone: 'Asia/Kolkata',
      calendar_id: 'NSE_EQ',
      synthetic: false,
    },
    {
      instrument_id: 'QNEXT:NIFTY-SYN',
      ticker: 'NIFTY-SYN',
      description: 'QNext Nifty Synthetic',
      type: 'index',
      prefix: 'QNEXT',
      currency: 'INR',
      timezone: 'Asia/Kolkata',
      calendar_id: 'NSE_EQ',
      synthetic: true,
    },
  ],
};

describe('QNextProvider', () => {
  it('exposes canonical QNext symbols to Vela', async () => {
    const provider = new QNextProvider({
      fetchImpl: jsonFetch({
        '/api/v1/symbols/': symbolsPayload,
      }),
    });

    await expect(provider.listSymbols()).resolves.toEqual([
      {
        ticker: 'QNEXT-CORE',
        description: 'Indices & SYN / SYN+',
        type: 'root',
        prefix: 'QNEXT',
        group: 'QNEXT-CORE',
      },
      {
        ticker: 'NIFTY',
        description: 'Nifty 50',
        type: 'index',
        prefix: 'NSE',
        group: 'QNEXT-CORE',
        default: true,
      },
      {
        ticker: 'NIFTY-SYN',
        description: 'QNext Nifty Synthetic',
        type: 'index',
        prefix: 'QNEXT',
        group: 'QNEXT-CORE',
      },
    ]);
  });

  it('orders index and synthetic pairs for the workspace picker', async () => {
    const tickers = [
      'BANKEX-SYN',
      'SENSEX',
      'MIDCPNIFTY-SYN',
      'BANKNIFTY',
      'NIFTY-SYN',
      'FINNIFTY',
      'BANKEX',
      'NIFTY',
      'SENSEX-SYN',
      'MIDCPNIFTY',
      'FINNIFTY-SYN',
      'BANKNIFTY-SYN',
    ];
    const provider = new QNextProvider({
      fetchImpl: jsonFetch({
        '/api/v1/symbols/': {
          symbols: tickers.map((ticker) => ({
            instrument_id: `TEST:${ticker}`,
            ticker,
            description: ticker,
            type: 'index',
            prefix: ticker.endsWith('-SYN') ? 'QNEXT' : 'NSE',
            currency: 'INR',
            timezone: 'Asia/Kolkata',
            calendar_id: 'NSE_EQ',
            synthetic: ticker.endsWith('-SYN'),
          })),
        },
      }),
    });

    const symbols = await provider.listSymbols();
    expect(symbols.map((symbol) => symbol.ticker)).toEqual([
      'QNEXT-CORE',
      'NIFTY',
      'NIFTY-SYN',
      'BANKNIFTY',
      'BANKNIFTY-SYN',
      'MIDCPNIFTY',
      'MIDCPNIFTY-SYN',
      'FINNIFTY',
      'FINNIFTY-SYN',
      'SENSEX',
      'SENSEX-SYN',
      'BANKEX',
      'BANKEX-SYN',
    ]);
  });

  it('keeps all 13 core symbols in the requested order and NSE 1m symbols separate', async () => {
    const core = [
      'NIFTY', 'NIFTY-SYN', 'NIFTY-SYN+', 'BANKNIFTY',
      'BANKNIFTY-SYN', 'MIDCPNIFTY', 'MIDCPNIFTY-SYN',
      'FINNIFTY', 'FINNIFTY-SYN', 'SENSEX', 'SENSEX-SYN',
      'BANKEX', 'BANKEX-SYN',
    ];
    const other = ['TCS', 'RELIANCE', 'NIFTY100'];
    const provider = new QNextProvider({
      fetchImpl: jsonFetch({
        '/api/v1/symbols/': {
          symbols: [...other, ...core].reverse().map((ticker) => ({
            instrument_id: ticker.startsWith('NIFTY-') && ticker.endsWith('SYN+')
              ? 'QNEXT:NIFTY-SYN+' : `TEST:${ticker}`,
            ticker,
            description: ticker,
            type: ticker === 'TCS' || ticker === 'RELIANCE' ? 'equity' : 'index',
            prefix: ticker.endsWith('SYN+') || ticker.endsWith('SYN')
              ? 'QNEXT' : 'NSE',
            currency: 'INR', timezone: 'Asia/Kolkata',
            calendar_id: 'NSE_EQ',
            synthetic: ticker.endsWith('SYN+') || ticker.endsWith('SYN'),
          })),
        },
      }),
    });
    const symbols = await provider.listSymbols();
    expect(symbols.filter((item) => item.type === 'root').map((item) => item.ticker))
      .toEqual(['QNEXT-CORE', 'QNEXT-NSE-1M']);
    expect(symbols.filter((item) => item.group === 'QNEXT-CORE' && item.type !== 'root')
      .map((item) => item.ticker)).toEqual(core);
    expect(symbols.filter((item) => item.group === 'QNEXT-NSE-1M' && item.type !== 'root')
      .map((item) => item.ticker)).toEqual(['NIFTY100', 'RELIANCE', 'TCS']);
    expect(symbols.find((item) => item.ticker === 'RELIANCE')?.description)
      .toContain('1m historical refresh');
    expect(symbols.find((item) => item.ticker === 'NIFTY')?.default).toBe(true);
    expect(symbols.find((item) => item.ticker === 'NIFTY100')?.default).toBe(true);
    expect(symbols.every((item) => !item.ticker.startsWith('MISSING_'))).toBe(true);
  });

  it('does not invent an NSE 1m category when no extra instruments are enabled', async () => {
    const provider = new QNextProvider({ fetchImpl: jsonFetch({
      '/api/v1/symbols/': symbolsPayload,
    }) });
    const symbols = await provider.listSymbols();
    expect(symbols.filter((symbol) => symbol.type === 'root').map((symbol) => symbol.ticker))
      .toEqual(['QNEXT-CORE']);
  });

  it('prefixes public API requests with the configured QNext base path', async () => {
    const calls: string[] = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      calls.push(target);
      if (target.startsWith('/qnext/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({
      apiBase: '/qnext/',
      fetchImpl,
    });

    await provider.listSymbols();
    expect(calls).toEqual(['/qnext/api/v1/symbols/']);
  });

  it('normalizes, de-duplicates and orders history bars', async () => {
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/bars/?')) {
        expect(target).toContain('instrument_id=NSE%3ANIFTY50');
        expect(target).toContain('timeframe=1m');
        return jsonResponse({
          bars: [
            { time: 3, open: 30, high: 31, low: 29, close: 30.5, volume: 3 },
            { time: 1, open: 10, high: 11, low: 9, close: 10.5, volume: 1 },
            { time: 3, open: 30, high: 32, low: 29, close: 31, volume: 4 },
            { time: 2, open: 20, high: 21, low: 19, close: 20.5, volume: 2 },
          ],
        });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    const bars = await provider.getBars('NIFTY', '1m', {
      from: 0,
      to: 10_000,
      limit: 2,
    });

    expect(bars).toEqual([
      { time: 2, open: 20, high: 21, low: 19, close: 20.5, volume: 2 },
      { time: 3, open: 30, high: 32, low: 29, close: 31, volume: 4 },
    ]);
  });

  it.each([
    ['1', '1m'],
    ['5', '5m'],
    ['60', '1h'],
    ['5S', '5s'],
    ['15S', '15s'],
    ['D', '1D'],
    ['1M', '1M'],
    ['1m', '1m'],
  ])('requests canonical candle history for Pine timeframe %s', async (requested, canonical) => {
    const synthetic = {
      ...symbolsPayload.symbols[1],
      instrument_id: 'QNEXT:NIFTY-SYN+',
      ticker: 'NIFTY-SYN+',
    };
    const bar = { time: 900, open: 10, high: 11, low: 9, close: 10.5, volume: 3 };
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'https://qnext.test');
      if (url.pathname === '/api/v1/symbols/') return jsonResponse({ symbols: [synthetic] });
      expect(url.pathname).toBe('/api/v1/bars/');
      expect(url.searchParams.get('timeframe')).toBe(canonical);
      expect(url.searchParams.get('instrument_id')).toBe(synthetic.instrument_id);
      return jsonResponse({ bars: [bar] });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    await expect(provider.getBars(synthetic.instrument_id, requested, {
      from: 0, to: 1_000,
    })).resolves.toEqual([bar]);
    await expect(provider.getBars(synthetic.instrument_id, requested, {
      to: Date.UTC(2026, 10, 13), limit: 1,
    })).resolves.toEqual([bar]);
  });

  it('preserves canonical final and quality metadata for Shadow-Live', async () => {
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/bars/?')) {
        return jsonResponse({
          bars: [
            {
              time: 100, open: 10, high: 11, low: 9, close: 10.5, volume: 3,
              final: false, quality: 'good', revision: 1, authority_provider: 'upstox',
            },
            {
              time: 200, open: 11, high: 12, low: 10, close: 11.5, volume: 4,
              final: true, quality: 'RECOVERED', revision: 2, authority_provider: 'upstox',
            },
          ],
        });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    await expect(
      provider.getCanonicalBars('NIFTY', '1m', { from: 0, to: 1_000 }),
    ).resolves.toEqual([
      {
        time: 100, open: 10, high: 11, low: 9, close: 10.5, volume: 3,
        final: false, quality: 'GOOD', revision: 1, authority_provider: 'upstox',
      },
      {
        time: 200, open: 11, high: 12, low: 10, close: 11.5, volume: 4,
        final: true, quality: 'RECOVERED', revision: 2, authority_provider: 'upstox',
      },
    ]);
  });
  it('preserves canonical corrections and independent outputs on shared history responses', async () => {
    const a = { time: 100, open: 10, high: 11, low: 9, close: 10, final: true, quality: 'good', revision: 0 };
    const b = { ...a, time: 200, close: 11 };
    const corrected = { ...a, close: 10.5, quality: 'recovered', revision: 2, authority_provider: 'upstox' };
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => String(input).startsWith('/api/v1/symbols/')
      ? jsonResponse(symbolsPayload) : jsonResponse({ bars: [b, a, corrected] })) as typeof fetch;
    const provider = new QNextProvider({ fetchImpl });
    const [first, second] = await Promise.all([
      provider.getCanonicalBars('NIFTY', '1m', { from: 0, to: 1000 }),
      provider.getCanonicalBars('NIFTY', '1m', { from: 0, to: 1000 }),
    ]);
    expect(first.map(bar => [bar.time, bar.close, bar.revision, bar.quality])).toEqual([
      [100, 10.5, 2, 'RECOVERED'], [200, 11, 0, 'GOOD'],
    ]);
    expect(first[0]?.authority_provider).toBe('upstox');
    expect(first[0]).not.toBe(second[0]);
    first[0]!.close = 99;
    expect(second[0]?.close).toBe(10.5);
  });
  it.each(['1s', '1S', '5s', '5S'])('loads persisted SYN+ %s history across a closed market without widening explicit ranges', async (timeframe) => {
    const now = Date.UTC(2026, 10, 29, 17, 34);
    const bar = {
      time: Date.UTC(2026, 10, 27, 10, 9, 55),
      open: 25000, high: 25002, low: 24999, close: 25001, volume: 12,
      final: true, quality: 'GOOD', authority_provider: 'qnext-syn-plus-shadow',
    };
    const synthetic = {
      ...symbolsPayload.symbols[1],
      instrument_id: 'QNEXT:NIFTY-SYN+',
      ticker: 'NIFTY-SYN+',
    };
    const requests: Array<{ from: number; to: number }> = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'https://qnext.test');
      if (url.pathname === '/api/v1/symbols/') return jsonResponse({ symbols: [synthetic] });
      expect(url.pathname).toBe('/api/v1/bars/');
      expect(url.searchParams.get('instrument_id')).toBe(synthetic.instrument_id);
      expect(url.searchParams.get('timeframe')).toBe(timeframe.toLowerCase());
      expect(url.searchParams.get('limit')).toBe('1500');
      const from = Number(url.searchParams.get('from_ms'));
      const to = Number(url.searchParams.get('to_ms'));
      requests.push({ from, to });
      return jsonResponse({ bars: from <= bar.time && bar.time < to ? [bar] : [] });
    }) as typeof fetch;
    const provider = new QNextProvider({ fetchImpl });
    const range = { to: now, limit: 1500 };
    await expect(provider.getBars(synthetic.instrument_id, timeframe, range))
      .resolves.toMatchObject([{ time: bar.time, close: bar.close, volume: bar.volume }]);
    await expect(provider.getCanonicalBars(synthetic.instrument_id, timeframe, range))
      .resolves.toMatchObject([bar]);
    const explicit = { ...range, from: now - 80_000 };
    await expect(provider.getBars(synthetic.instrument_id, timeframe, explicit)).resolves.toEqual([]);
    await expect(provider.getCanonicalBars(synthetic.instrument_id, timeframe, explicit)).resolves.toEqual([]);
    expect(requests).toEqual([
      { from: now - 7 * 86_400_000, to: now },
      { from: now - 7 * 86_400_000, to: now },
      { from: explicit.from, to: now },
      { from: explicit.from, to: now },
    ]);
  });

  it('pads 15s history across weekends and holidays', async () => {
    const now = Date.UTC(2026, 9, 4, 18, 2, 0);
    let barsURL = '';
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/bars/?')) {
        barsURL = target;
        return jsonResponse({ bars: [] });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    await provider.getBars('NIFTY', '15s', { to: now, limit: 1_000 });

    const parsed = new URL(barsURL, 'https://example.test');
    const from = Number(parsed.searchParams.get('from_ms'));
    const to = Number(parsed.searchParams.get('to_ms'));
    expect(parsed.searchParams.get('timeframe')).toBe('15s');
    expect(to - from).toBe(7 * 24 * 60 * 60 * 1000);
  });

  it('pads 30s history across weekends and holidays', async () => {
    const now = Date.UTC(2026, 9, 4, 18, 2, 0);
    let barsURL = '';
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/bars/?')) {
        barsURL = target;
        return jsonResponse({ bars: [] });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    await provider.getBars('NIFTY', '30s', { to: now, limit: 1_000 });

    const parsed = new URL(barsURL, 'https://example.test');
    const from = Number(parsed.searchParams.get('from_ms'));
    const to = Number(parsed.searchParams.get('to_ms'));
    expect(parsed.searchParams.get('timeframe')).toBe('30s');
    expect(to - from).toBe(7 * 24 * 60 * 60 * 1000);
  });

  it('keeps calendar-month history requests bounded and distinct from minutes', async () => {
    const now = Date.UTC(2026, 8, 25, 12, 0, 0);
    let barsURL = '';
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/bars/?')) {
        barsURL = target;
        return jsonResponse({ bars: [] });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    await provider.getBars('NIFTY', '12M', { to: now, limit: 500 });

    const parsed = new URL(barsURL, 'https://example.test');
    expect(parsed.searchParams.get('timeframe')).toBe('12M');
    const from = Number(parsed.searchParams.get('from_ms'));
    const to = Number(parsed.searchParams.get('to_ms'));
    expect(to - from).toBeLessThanOrEqual(366 * 24 * 60 * 60 * 1000);
    expect(to - from).toBeGreaterThan(300 * 24 * 60 * 60 * 1000);
  });

  it('passes the resolved NSE calendar windows to Vela', async () => {
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/calendar/?')) {
        expect(target).toContain('instrument_id=NSE%3ANIFTY50');
        expect(target).toContain('session=regular');
        return jsonResponse({
          calendar_id: 'NSE_EQ',
          version: 'nse-equities-2026-v1',
          timezone: 'Asia/Kolkata',
          session: 'regular',
          windows: [
            [200, 300],
            [100, 150],
          ],
        });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({ fetchImpl });
    await expect(
      provider.getCalendar('NSE:NIFTY', {
        from: 0,
        to: 1_000,
        session: 'regular',
      }),
    ).resolves.toEqual([
      [100, 150],
      [200, 300],
    ]);
  });

  it('subscribes to canonical live bars over the QNext stream', async () => {
    const sockets: FakeSocket[] = [];
    const provider = new QNextProvider({
      fetchImpl: jsonFetch({
        '/api/v1/symbols/': symbolsPayload,
      }),
      webSocketFactory: (url) => {
        expect(url).toContain('/api/v1/stream');
        const socket = new FakeSocket();
        sockets.push(socket);
        return socket;
      },
      reconnectDelayMs: 60_000,
    });

    const onBar = vi.fn();
    const unsubscribe = provider.subscribe('NIFTY', '1m', onBar);

    await waitFor(() => sockets.length === 1);
    const socket = sockets[0];
    socket.open();

    expect(socket.sent[0]).toEqual({
      op: 'subscribe',
      channel: 'bars',
      symbol: 'NSE:NIFTY50',
      timeframe: '1m',
    });

    socket.message({
      op: 'subscribed',
      stream_id: 'bars:NSE:NIFTY50:1m',
      seq: 0,
    });
    socket.message({
      op: 'update',
      stream_id: 'bars:NSE:NIFTY50:1m',
      seq: 1,
      bar: {
        time: 100,
        open: 10,
        high: 12,
        low: 9,
        close: 11,
        volume: 20,
      },
    });

    expect(onBar).toHaveBeenCalledWith({
      time: 100,
      open: 10,
      high: 12,
      low: 9,
      close: 11,
      volume: 20,
    });

    unsubscribe();
    expect(socket.sent.at(-1)).toEqual({
      op: 'unsubscribe',
      stream_id: 'bars:NSE:NIFTY50:1m',
    });
  });

  it('falls back to REST polling when the public WebSocket cannot open', async () => {
    const sockets: FakeSocket[] = [];
    let barsRequests = 0;
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/qnext/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/qnext/api/v1/bars/?')) {
        barsRequests += 1;
        return jsonResponse({
          bars: [
            {
              time: 1_000,
              open: 23000,
              high: 23010,
              low: 22995,
              close: 23005 + barsRequests,
              volume: 0,
            },
          ],
        });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({
      apiBase: '/qnext',
      fetchImpl,
      webSocketFactory: () => {
        const socket = new FakeSocket();
        sockets.push(socket);
        return socket;
      },
      pollIntervalMs: 5,
      reconnectDelayMs: 60_000,
    });

    const onBar = vi.fn();
    const unsubscribe = provider.subscribe('NIFTY', '15s', onBar);

    await waitFor(() => sockets.length === 1);
    sockets[0].close();

    await waitFor(() => barsRequests >= 1 && onBar.mock.calls.length >= 1);
    expect(onBar.mock.calls[0][0]).toMatchObject({
      time: 1_000,
      open: 23000,
      high: 23010,
      low: 22995,
    });

    unsubscribe();
    const requestsAfterUnsubscribe = barsRequests;
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(barsRequests).toBe(requestsAfterUnsubscribe);
  });

  it('promotes from REST polling back to WSS when a later retry opens', async () => {
    const sockets: FakeSocket[] = [];
    let barsRequests = 0;
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/qnext/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/qnext/api/v1/bars/?')) {
        barsRequests += 1;
        return jsonResponse({
          bars: [
            {
              time: 1_000,
              open: 23000,
              high: 23010,
              low: 22995,
              close: 23005 + barsRequests,
              volume: 0,
            },
          ],
        });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({
      apiBase: '/qnext',
      fetchImpl,
      webSocketFactory: () => {
        const socket = new FakeSocket();
        sockets.push(socket);
        return socket;
      },
      pollIntervalMs: 5,
      reconnectDelayMs: 5,
    });

    const onBar = vi.fn();
    const unsubscribe = provider.subscribe('NIFTY', '15s', onBar);

    await waitFor(() => sockets.length === 1);
    sockets[0].close();
    await waitFor(() => barsRequests >= 1 && sockets.length >= 2);

    const beforeOpen = barsRequests;
    sockets[1].open();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(barsRequests).toBe(beforeOpen);

    unsubscribe();
  });

  it('heals RESYNC_REQUIRED with a REST snapshot before fresh live subscribe', async () => {
    const sockets: FakeSocket[] = [];
    let barsRequests = 0;
    const fetchImpl = vi.fn(async (input: RequestInfo | URL) => {
      const target = String(input);
      if (target.startsWith('/api/v1/symbols/')) {
        return jsonResponse(symbolsPayload);
      }
      if (target.startsWith('/api/v1/bars/?')) {
        barsRequests += 1;
        return jsonResponse({
          bars: [
            { time: 100, open: 10, high: 12, low: 9, close: 11, volume: 20 },
            { time: 200, open: 11, high: 13, low: 10, close: 12, volume: 25 },
          ],
        });
      }
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const provider = new QNextProvider({
      fetchImpl,
      webSocketFactory: () => {
        const socket = new FakeSocket();
        sockets.push(socket);
        return socket;
      },
      reconnectDelayMs: 60_000,
    });
    const onBar = vi.fn();
    const unsubscribe = provider.subscribe('NIFTY', '1m', onBar);

    await waitFor(() => sockets.length === 1);
    const socket = sockets[0];
    socket.open();
    socket.message({
      op: 'subscribed',
      stream_id: 'bars:NSE:NIFTY50:1m',
      seq: 7,
    });
    socket.message({
      op: 'resync_required',
      stream_id: 'bars:NSE:NIFTY50:1m',
    });

    await waitFor(() => barsRequests === 1 && socket.sent.length >= 2);
    expect(onBar).toHaveBeenNthCalledWith(1, {
      time: 100,
      open: 10,
      high: 12,
      low: 9,
      close: 11,
      volume: 20,
    });
    expect(onBar).toHaveBeenNthCalledWith(2, {
      time: 200,
      open: 11,
      high: 13,
      low: 10,
      close: 12,
      volume: 25,
    });
    expect(socket.sent.at(-1)).toEqual({
      op: 'subscribe',
      channel: 'bars',
      symbol: 'NSE:NIFTY50',
      timeframe: '1m',
    });

    unsubscribe();
  });

});

function jsonFetch(routes: Record<string, unknown>): typeof fetch {
  return vi.fn(async (input: RequestInfo | URL) => {
    const target = String(input);
    for (const [prefix, payload] of Object.entries(routes)) {
      if (target.startsWith(prefix)) {
        return jsonResponse(payload);
      }
    }
    return new Response(null, { status: 404 });
  }) as typeof fetch;
}

function jsonResponse(payload: unknown): Response {
  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

async function waitFor(predicate: () => boolean): Promise<void> {
  const deadline = Date.now() + 1_000;
  while (!predicate()) {
    if (Date.now() > deadline) {
      throw new Error('condition was not met');
    }
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
}

class FakeSocket {
  readyState = 0;
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  sent: Array<Record<string, unknown>> = [];

  send(data: string): void {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }

  close(): void {
    this.readyState = 3;
    this.onclose?.({} as CloseEvent);
  }

  open(): void {
    this.readyState = 1;
    this.onopen?.({} as Event);
  }

  message(message: Record<string, unknown>): void {
    this.onmessage?.({ data: JSON.stringify(message) } as MessageEvent);
  }
}

it('normalizes chronological history without changing duplicate or out-of-order precedence', () => {
  const bar = (time:number,close:number) => ({time,open:close,high:close+1,low:close-1,close,volume:2,revision:1});
  const a = bar(1,10), b = bar(2,11), c = bar(3,12), corrected = {...b,close:12,revision:2};
  expect(normalizeBars([a,b,corrected,c])).toEqual([a,corrected,c]);
  expect(normalizeBars([c,b,a,corrected,{...c,open:NaN}])).toEqual([a,corrected,c]);
  expect(normalizeBars([a,b,c])[0]).not.toBe(a);
  const input = Array.from({length:12000},(_,i)=>bar(i,100+i));
  expect(normalizeBars(input)).toEqual(input);
  expect(normalizeBars([...input].reverse())).toEqual(input);
});

it('never lets later stale revisions overwrite corrected history on either normalization path', () => {
  const a = {time:1,open:10,high:12,low:9,close:11,revision:3};
  const stale = {...a,close:10,revision:2};
  const same = {...a,close:12};
  const b = {...a,time:2,revision:0};
  expect(normalizeBars([a,stale,b])).toEqual([a,b]);
  expect(normalizeBars([b,a,stale])).toEqual([a,b]);
  expect(normalizeBars([a,stale,same,b])[0]).toEqual(same);
  expect(normalizeBars([a,{...stale,revision:NaN},b])[0]).toEqual(a);
});
