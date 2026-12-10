export interface PriceRow { price: number; buy: number; sell: number; unknown: number }
export interface Flow { coverage: string; source_id?: string; bars: { time: number; rows: PriceRow[] }[] }
export const EMPTY_FLOW: Flow = { coverage: 'UNAVAILABLE', bars: [] };
export function parseFlow(value: unknown): Flow {
  const v = value as Partial<Flow> | null;
  if (!v || (v.coverage !== 'CAPTURED_PARTIAL' && v.coverage !== 'FUTURES_PROXY_ESTIMATED') || !Array.isArray(v.bars) || v.bars.length > 240) return EMPTY_FLOW;
  const proxy = v.coverage === 'FUTURES_PROXY_ESTIMATED';
  if (proxy && (typeof v.source_id !== 'string' || !v.source_id || v.source_id.length > 128)) return EMPTY_FLOW;
  let count = 0;
  const times = new Set<number>();
  for (const b of v.bars) {
    if (!b || !Number.isSafeInteger(b.time) || times.has(b.time) || !Array.isArray(b.rows)) return EMPTY_FLOW;
    times.add(b.time);
    count += b.rows.length;
    if (count > 8192 || b.rows.some(r => !r || ![r.price, r.buy, r.sell, r.unknown].every(Number.isFinite) || r.price <= 0 || Math.min(r.buy, r.sell, r.unknown) < 0 || (proxy && (r.buy !== 0 || r.sell !== 0)))) return EMPTY_FLOW;
  }
  return { coverage: v.coverage, source_id: v.source_id, bars: v.bars };
}
export function buildVisibleProfile(rows: Iterable<PriceRow>, fraction: number) {
  const byPrice = new Map<number, PriceRow>();
  for (const r of rows) {
    const p = byPrice.get(r.price) ?? { price: r.price, buy: 0, sell: 0, unknown: 0 };
    p.buy += r.buy; p.sell += r.sell; p.unknown += r.unknown;
    byPrice.set(r.price, p);
  }
  const volume = (r: PriceRow) => r.buy + r.sell + r.unknown;
  const sorted = [...byPrice.values()].filter(r => volume(r) > 0).sort((a,b) => a.price-b.price);
  if (!sorted.length) return null;
  let poc = 0, total = 0, delta = 0, unknown = 0;
  for (let i=0; i<sorted.length; i++) {
    const r = sorted[i]!;
    total += volume(r); delta += r.buy-r.sell; unknown += r.unknown;
    if (volume(r) > volume(sorted[poc]!)) poc = i;
  }
  if (!Number.isFinite(total) || total <= 0) return null;
  let lo = poc, hi = poc, sum = volume(sorted[poc]!);
  const target = total * Math.max(0.05, Math.min(1, fraction));
  while (sum < target && (lo > 0 || hi < sorted.length-1)) {
    if (lo > 0 && (hi === sorted.length-1 || volume(sorted[lo-1]!) >= volume(sorted[hi+1]!))) sum += volume(sorted[--lo]!);
    else sum += volume(sorted[++hi]!);
  }
  return { rows: sorted, total, delta, unknown, poc: sorted[poc]!.price, val: sorted[lo]!.price, vah: sorted[hi]!.price, max: volume(sorted[poc]!) };
}

// A renderer retains only its last visible profile. Poll payload row arrays
// are immutable for their lifetime; identity and ordered membership are exact
// cache keys, unlike a timestamp range that can conceal changed/repaired rows.
export function createVisibleProfileCache() {
  let previous: readonly (readonly PriceRow[])[] | undefined;
  let previousFraction = 0;
  let result: ReturnType<typeof buildVisibleProfile> = null;
  return (groups: readonly (readonly PriceRow[])[], fraction: number) => {
    if (previous && previousFraction === fraction && previous.length === groups.length &&
        groups.every((group, i) => group === previous![i])) return result;
    function* rows() {
      for (const group of groups) yield* group;
    }
    result = buildVisibleProfile(rows(), fraction);
    previous = groups.slice();
    previousFraction = fraction;
    return result;
  };
}
