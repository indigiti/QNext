import { describe, expect, it } from 'vitest';
import { projectCaliCell, litCellCount } from '../src/charts/calicells/model';

const bar = Object.freeze({ time: 1000, open: 100, high: 105, low: 95, close: 102 });
const reading = { barTime: 1000, availableAt: 2000, expectedReturnPct: 10, reversalProbability: 0.75 };

describe('CaliCells reading contract', () => {
  it('does not invent missing readings or mutate canonical bars', () => {
    expect(projectCaliCell(bar, undefined, 2000)).toEqual({ ...bar, reversalProbability: null });
    expect(bar.close).toBe(102);
  });
  it('preserves true wicks and clamps the model body', () => {
    expect(projectCaliCell(bar, reading, 2000)).toEqual({ ...bar, close: 105, reversalProbability: 0.75 });
    expect(projectCaliCell(bar, { ...reading, expectedReturnPct: -20 }, 2000).close).toBe(95);
  });
  it('withholds future, invalid, or mismatched readings', () => {
    for (const r of [
      reading,
      { ...reading, barTime: 900, availableAt: 1500 },
      { ...reading, availableAt: 999 },
      { ...reading, availableAt: 1500, expectedReturnPct: NaN },
      { ...reading, availableAt: 1500, reversalProbability: 1.1 },
      { ...reading, availableAt: 1500, reversalProbability: NaN },
    ]) expect(projectCaliCell(bar, r, 1500).reversalProbability).toBeNull();
  });
  it('illuminates only the supplied reversal probability', () => {
    expect(litCellCount(0.75, 12)).toBe(9);
    expect(litCellCount(null, 12)).toBe(0);
    expect(litCellCount(1, 12)).toBe(12);
    expect(litCellCount(0, 12)).toBe(0);
  });
});
