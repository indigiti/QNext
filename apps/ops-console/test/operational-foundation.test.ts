import { afterEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { OpsAPI } from '../src/api';

describe('Admin operational foundation', () => {
  afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

  it('sends the loaded revision with configuration replacement', async () => {
    const fetcher: typeof fetch = async (input, init) => {
      expect(init?.signal).toBeDefined();
      const route = new URL(String(input), 'https://test.invalid').searchParams.get('route');
      if (route === '/config-snapshot') return new Response(JSON.stringify({ config: { timeframes: ['1m'] }, version: 'test-version' }));
      expect(route).toBe('/config');
      expect(init?.method).toBe('PUT');
      expect(JSON.parse(String(init?.body))).toEqual({ config: { timeframes: ['1m'] }, expected_version: 'test-version' });
      return new Response(JSON.stringify({ saved: true }));
    };
    const api = new OpsAPI({ fetcher });
    const snapshot = await api.configSnapshot();
    expect(await api.saveConfig(snapshot.config, snapshot.version)).toEqual({ saved: true });
  });

  it('joins concurrent default telemetry requests but never caches or joins writes', async () => {
    const fetcher = vi.fn(async () => new Response(JSON.stringify({ ok: true })));
    vi.stubGlobal('fetch', fetcher);
    const a = new OpsAPI(), b = new OpsAPI();
    await Promise.all([a.status(), b.status()]);
    expect(fetcher).toHaveBeenCalledTimes(1);
    await a.status();
    expect(fetcher).toHaveBeenCalledTimes(2);
    await Promise.all([a.service('start'), b.service('start')]);
    expect(fetcher).toHaveBeenCalledTimes(4);
    await Promise.all([a.storageHealth(), b.storageHealth(), a.storagePolicy(), b.storagePolicy()]);
    expect(fetcher).toHaveBeenCalledTimes(6);
    await Promise.all([a.storageHealth(), b.storagePolicy()]);
    expect(fetcher).toHaveBeenCalledTimes(8);
  });

  it('packages every pretty-route destination and preserves aliases', () => {
    const router = readFileSync(new URL('../src/admin-router.ts', import.meta.url), 'utf8');
    const materialize = readFileSync(new URL('../scripts/materialize-routes.mjs', import.meta.url), 'utf8');
    const map = router.split('const routeByView:')[1]?.split('};')[0] ?? '';
    const routes = [...map.matchAll(/\w+: '([^']+)'/g)].map(m => m[1]);
    expect(routes).toHaveLength(19);
    for (const route of routes) expect(materialize).toContain("'" + route + "'");
    for (const alias of ['runtime', 'market-directory', 'indicators-intelligence']) expect(materialize).toContain("'" + alias + "'");
  });

  it('does not poll hidden views or overlap pending reads', async () => {
    vi.useFakeTimers();
    const fakeDocument = { visibilityState: 'visible', body: { dataset: { opsView: 'dashboard' } }, addEventListener: vi.fn() };
    vi.stubGlobal('document', fakeDocument);
    let routeChanged: () => void = () => {};
    vi.stubGlobal('MutationObserver', class {
      constructor(callback: () => void) { routeChanged = callback; }
      observe() {}
    });
    const { pollPage } = await import('../src/page-polling');
    let release: (() => void) | undefined;
    const load = vi.fn(() => new Promise<void>(resolve => { release = resolve; }));
    const dispose = pollPage('synthetic', 5000, load);
    try {
      await vi.advanceTimersByTimeAsync(6000);
      expect(load).not.toHaveBeenCalled();
      expect(vi.getTimerCount()).toBe(0);
      fakeDocument.body.dataset.opsView = 'synthetic';
      routeChanged();
      await vi.advanceTimersByTimeAsync(0);
      expect(load).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(10000);
      expect(load).toHaveBeenCalledTimes(1);
      fakeDocument.visibilityState = 'hidden';
      routeChanged();
      release?.();
      await vi.advanceTimersByTimeAsync(10000);
      expect(load).toHaveBeenCalledTimes(1);
      expect(vi.getTimerCount()).toBe(0);
      // Switch views before a queued microtask has invoked its loader.
      fakeDocument.visibilityState = 'visible';
      routeChanged();
      fakeDocument.body.dataset.opsView = 'dashboard';
      routeChanged();
      await vi.advanceTimersByTimeAsync(0);
      expect(load).toHaveBeenCalledTimes(1);
      expect(vi.getTimerCount()).toBe(0);
      fakeDocument.body.dataset.opsView = 'synthetic';
      routeChanged();
      await vi.advanceTimersByTimeAsync(0);
      expect(load).toHaveBeenCalledTimes(2);
      fakeDocument.body.dataset.opsView = 'dashboard';
      routeChanged();
      release?.();
      await vi.advanceTimersByTimeAsync(0);
      expect(vi.getTimerCount()).toBe(0);
    } finally { dispose(); }
  });
});
