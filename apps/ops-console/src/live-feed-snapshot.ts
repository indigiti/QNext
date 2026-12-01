// One short-lived, in-flight-coalesced public feed snapshot for authenticated
// Admin widgets. No additional WebSocket, dependencies, or persistent cache.
let cached: unknown;
let receivedAt = 0;
let pending: Promise<unknown> | undefined;

export function readLiveFeed<T>(): Promise<T> {
  if (pending) return pending as Promise<T>;
  if (cached !== undefined && Date.now() - receivedAt < 4_000) {
    return Promise.resolve(cached as T);
  }
  pending = (async () => {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 8_000);
    try {
      const response = await fetch(new URL('/qnext/api/v1/feed-status/', location.origin), {
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        signal: controller.signal,
      });
      if (!response.ok) throw new Error('Feed status HTTP ' + response.status);
      cached = await response.json();
      receivedAt = Date.now();
      return cached;
    } finally {
      window.clearTimeout(timeout);
      pending = undefined;
    }
  })();
  return pending as Promise<T>;
}
