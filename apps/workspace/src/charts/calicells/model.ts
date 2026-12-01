// Independent QNext implementation inspired by Calibrain's model-cell visualization.
export interface PriceBar {
  time: number; open: number; high: number; low: number; close: number;
}
export interface CaliReading {
  barTime: number;
  availableAt: number;
  expectedReturnPct: number;
  reversalProbability: number;
  originOpen?: number; originHigh?: number; originLow?: number; originClose?: number;
}
export interface CaliCell extends PriceBar {
  reversalProbability: number | null;
}
export function projectCaliCell(bar: PriceBar, reading: CaliReading | undefined, cutoff: number): CaliCell {
  const raw = { ...bar, reversalProbability: null };
  if (!reading || reading.barTime !== bar.time ||
      !Number.isFinite(cutoff) || !Number.isFinite(reading.availableAt) ||
      reading.availableAt < bar.time || reading.availableAt > cutoff ||
      !Number.isFinite(reading.expectedReturnPct) ||
      !Number.isFinite(reading.reversalProbability) ||
      reading.reversalProbability < 0 || reading.reversalProbability > 1 ||
      ![bar.open, bar.high, bar.low, bar.close].every(Number.isFinite) ||
      bar.low > bar.high) return raw;
  if ((reading.originOpen !== undefined && reading.originOpen !== bar.open) ||
      (reading.originHigh !== undefined && reading.originHigh !== bar.high) ||
      (reading.originLow !== undefined && reading.originLow !== bar.low) ||
      (reading.originClose !== undefined && reading.originClose !== bar.close)) return raw;
  const expected = bar.close * (1 + reading.expectedReturnPct / 100);
  if (!Number.isFinite(expected)) return raw;
  return {
    ...bar,
    close: Math.max(bar.low, Math.min(bar.high, expected)),
    reversalProbability: reading.reversalProbability,
  };
}
export function litCellCount(probability: number | null, count: number): number {
  if (probability === null || !Number.isFinite(probability) || probability < 0 ||
      probability > 1 || !Number.isSafeInteger(count) || count < 0) return 0;
  return Math.round(probability * count);
}
