import { describe, expect, it, vi } from 'vitest';
import type { LabChartSnapshot } from '../src/intelligence-lab-snapshot';

import {
  augmentPineIntelligenceContracts,
  discoverPineScalarFeatures,
  instrumentPineSource,
  recoverPineFeatureRuns,
} from '../src/pine-intelligence-contract';

describe('Pine Intelligence Lab auto-contract', () => {
  it('discovers safe top-level scalar state without selecting drawings or inputs', () => {
    const source = [
      '//@version=6',
      'indicator("Order Block", overlay=true)',
      'pivotLength = input.int(5, "Pivot")',
      'var int structureTrend = 0',
      'var float lastSwingHigh = na',
      'var float lastSwingLow = na',
      'bool bullishChoch = structureTrend == -1 and close > lastSwingHigh',
      'bearishChoch = structureTrend == 1 and close < lastSwingLow',
      'array<float> bullTops = array.new_float()',
      'var box activeBox = na',
      'if bullishChoch',
      '    float localTop = high',
    ].join('\n');

    expect(discoverPineScalarFeatures(source)).toEqual([
      { name: 'structureTrend', kind: 'number' },
      { name: 'lastSwingHigh', kind: 'number' },
      { name: 'lastSwingLow', kind: 'number' },
      { name: 'bullishChoch', kind: 'boolean' },
      { name: 'bearishChoch', kind: 'boolean' },
    ]);
  });

  it('adds hidden plots only to the Lab clone', () => {
    const source = '//@version=6\nindicator("Demo")\nvar int trend = 0';
    const instrumented = instrumentPineSource(source, [
      { name: 'trend', kind: 'number' },
      { name: 'breakout', kind: 'boolean' },
    ]);

    expect(instrumented).toContain(
      'plot(float(trend), "QNEXT_FEATURE__trend", display=display.none)',
    );
    expect(instrumented).toContain(
      'plot(breakout ? 1.0 : 0.0, "QNEXT_FEATURE__breakout", display=display.none)',
    );
    expect(source).not.toContain('QNEXT_FEATURE__');
  });
});


it('does not fetch history for scripts without discoverable scalar features', async () => {
  const snapshot: LabChartSnapshot = {
    schema:'QNEXT.INTELLIGENCE.LAB.CHART_SNAPSHOT/1',feature_schema_version:'qnext-chart-indicators-v2',
    created_at_ms:1,instrument_id:'NSE:NIFTY50',timeframe:'1m',indicator_configuration_hash:'test',
    indicators:[{instance_id:'a',title:'Drawings',kind:'script',language:'pine',
      source:'//@version=6\nindicator("Drawings")\nvar box activeBox = na',source_hash:'test',
      inputs:{},configuration_hash:'test',historical_feature_names:[],current_feature_names:[]}],
    feature_rows:[],current_features:{},
  };
  const fetchBars = vi.fn(async()=>[]);
  expect(await augmentPineIntelligenceContracts(snapshot,fetchBars)).toBe(snapshot);
  expect(fetchBars).not.toHaveBeenCalled();
});

it('isolates rejected grouped and individual Pine runs while preserving successful features', async () => {
  const candidates = [{name:'good',kind:'number' as const},{name:'bad',kind:'boolean' as const},{name:'alsoGood',kind:'number' as const}];
  const run = vi.fn(async (selected:typeof candidates) => {
    if (selected.length > 1 || selected[0]!.name === 'bad') throw new Error('unsupported plot');
    return new Map([[selected[0]!.name,[{time:1,value:2}]]]);
  });
  expect([...await recoverPineFeatureRuns(candidates,run)].map(([key])=>key)).toEqual(['good','alsoGood']);
  expect(run).toHaveBeenCalledTimes(4);
  const partial = vi.fn(async(selected:typeof candidates)=>new Map(selected.filter(c=>c.name!=='bad').map(c=>[c.name,[{time:1,value:2}]])));
  await recoverPineFeatureRuns(candidates,partial);
  expect(partial).toHaveBeenCalledTimes(2);
});
