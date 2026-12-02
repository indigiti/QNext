import { describe, expect, it, vi } from 'vitest';
import { registerOptionalChartExtensions } from '../src/charts/optional-extensions';

describe('optional chart extension startup', () => {
  it('isolates both module-load and registration failures and continues startup', async () => {
    const importError = new Error('missing chunk');
    const registrationError = new Error('registration failed');
    const healthy = vi.fn();
    const report = vi.fn();
    await registerOptionalChartExtensions([
      { name: 'CaliCells', load: async () => { throw importError; } },
      { name: 'Footprint', load: async () => () => { throw registrationError; } },
      { name: 'Trend', load: async () => healthy },
    ], report);
    expect(report.mock.calls).toEqual([['CaliCells', importError], ['Footprint', registrationError]]);
    expect(healthy).toHaveBeenCalledTimes(1);
  });
  it('registers successful modules in declaration order', async () => {
    const calls: string[] = [];
    const report = vi.fn();
    await registerOptionalChartExtensions([
      { name: 'first', load: async () => () => { calls.push('first'); } },
      { name: 'second', load: async () => () => { calls.push('second'); } },
    ], report);
    expect(calls).toEqual(['first', 'second']);
    expect(report).not.toHaveBeenCalled();
  });
});
