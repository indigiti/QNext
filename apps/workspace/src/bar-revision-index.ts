/** A bounded exact numeric snapshot, independent of mutable chart bar identity.
 * No probabilistic hash or timestamp-only shortcut may hide an older correction.
 * The caller supplies the first proven changed index when publishing a snapshot.
 */
export type RevisionBar = {
  time: number; open: number; high: number; low: number; close: number; volume?: number;
};

export class BarRevisionIndex {
  private data = new Float64Array(0);
  private count = 0;
  private readonly stride: number;

  constructor(private readonly maxBars: number, private readonly includeVolume = false) {
    this.stride = includeVolume ? 7 : 5;
  }

  get length(): number { return this.count; }
  get capacityBytes(): number { return this.data.byteLength; }

  clear(): void {
    this.data = new Float64Array(0);
    this.count = 0;
  }

  prefix(bars: readonly RevisionBar[], count = bars.length): number {
    if (count > this.maxBars) return 0;
    const limit = Math.min(count, this.count);
    const data = this.data;
    for (let i = 0, offset = 0; i < limit; i++, offset += this.stride) {
      const bar = bars[i]!;
      if (!Object.is(bar.time, data[offset]) ||
          !Object.is(bar.open, data[offset + 1]) ||
          !Object.is(bar.high, data[offset + 2]) ||
          !Object.is(bar.low, data[offset + 3]) ||
          !Object.is(bar.close, data[offset + 4])) return i;
      if (this.includeVolume &&
          ((bar.volume === undefined ? 0 : 1) !== data[offset + 5] ||
           !Object.is(bar.volume ?? 0, data[offset + 6]))) return i;
    }
    return limit;
  }

  /** The provider's unchanged revision fence guarantees no earlier edits.
   * A normal append can still finalize or revise the previous forming tail.
   * Call only after validating window identity and a single-bar append. */
  fencedTailPrefix(bars: readonly RevisionBar[], requestedCount = bars.length): number {
    const count = this.count;
    if (count === 0 || (requestedCount !== count && requestedCount !== count + 1) ||
        requestedCount > this.maxBars || !Object.is(bars[0]?.time, this.data[0]) ||
        !Object.is(bars[count - 1]?.time, this.data[(count - 1) * this.stride]) ||
        (requestedCount > count && !(bars[count]!.time > bars[count - 1]!.time))) {
      return this.prefix(bars, requestedCount);
    }
    return this.matchesAt(bars, count - 1) ? count : count - 1;
  }

  // The caller must establish that the prefix preceding index is unchanged.
  // Exact tail comparison avoids allocating a second revision array.
  matchesAt(bars: readonly RevisionBar[], index: number): boolean {
    const bar = bars[index];
    if (!bar || index < 0 || index >= this.count) return false;
    const offset = index * this.stride;
    return Object.is(bar.time, this.data[offset]) &&
      Object.is(bar.open, this.data[offset + 1]) &&
      Object.is(bar.high, this.data[offset + 2]) &&
      Object.is(bar.low, this.data[offset + 3]) &&
      Object.is(bar.close, this.data[offset + 4]) &&
      (!this.includeVolume || ((bar.volume === undefined ? 0 : 1) === this.data[offset + 5] &&
        Object.is(bar.volume ?? 0, this.data[offset + 6])));
  }

  capture(bars: readonly RevisionBar[], prefix = 0, count = bars.length): void {
    if (count > this.maxBars) { this.clear(); return; }
    const start = Math.max(0, Math.min(prefix, count, this.count));
    const needed = count * this.stride;
    if (needed > this.data.length) {
      const capacity = Math.min(this.maxBars * this.stride,
        Math.max(needed, this.data.length * 2, 64 * this.stride));
      const next = new Float64Array(capacity);
      next.set(this.data.subarray(0, start * this.stride));
      this.data = next;
    }
    for (let i = start, offset = start * this.stride; i < count; i++, offset += this.stride) {
      const bar = bars[i]!;
      this.data[offset] = bar.time;
      this.data[offset + 1] = bar.open;
      this.data[offset + 2] = bar.high;
      this.data[offset + 3] = bar.low;
      this.data[offset + 4] = bar.close;
      if (this.includeVolume) {
        this.data[offset + 5] = bar.volume === undefined ? 0 : 1;
        this.data[offset + 6] = bar.volume ?? 0;
      }
    }
    this.count = count;
  }
}
