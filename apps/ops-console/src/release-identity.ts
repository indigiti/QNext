import type { ReleaseManifest } from './live-certification-model';

// Immutable public identity, shared between Admin routes; never cache failures.
let cached: ReleaseManifest | undefined;
let receivedAt = 0;
let pending: Promise<ReleaseManifest> | undefined;
export function readReleaseIdentity(force = false): Promise<ReleaseManifest> {
  if (pending) return pending;
  if (!force && cached && Date.now() - receivedAt < 60_000) return Promise.resolve(cached);
  pending = Promise.resolve().then(async () => {
    const response = await fetch(new URL('/qnext/qnext-release.json', location.origin), {
      credentials:'same-origin', cache:'no-store', headers:{Accept:'application/json'}, signal:AbortSignal.timeout(8000),
    });
    if (!response.ok) throw new Error('Release identity HTTP ' + response.status);
    const value = await response.json() as ReleaseManifest;
    cached = value; receivedAt = Date.now();
    return value;
  }).catch(error => { cached = undefined; receivedAt = 0; throw error; }).finally(() => { pending = undefined; });
  return pending;
}
