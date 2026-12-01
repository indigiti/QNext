import { describe, expect, it } from 'vitest';
import { captureCaliStyle, sanitizeCaliStyle, caliStylePatch, applyCaliStyleToState } from '../src/charts/calicells/style-presets';
import { sanitizeIndicatorTemplates } from '../src/indicator-templates';
import type { ChartState } from '@luxalgo/vela/workspace';

describe('CaliFlow presets',()=>{
  it('freezes defaults, filters unknown keys, and preserves unrelated chart state',()=>{
    const chart:ChartState={id:'c1',symbol:'NSE:NIFTY',timeframe:'1m',priceStyle:'qnext-calicells-footprint',drawings:{keep:1},rendererConfig:{theme:{keep:true},chartTypes:{'qnext-calicells-footprint':{cellOpacity:42,showProfile:false,unsafe:'ignore'},other:{keep:true}}}};
    const preset=captureCaliStyle(chart)!;
    expect(preset.settings.cellOpacity).toBe(42);
    expect(preset.settings.showProfile).toBe(false);
    expect(preset.settings.showLevels).toBe(true);
    expect(preset.settings.unsafe).toBeUndefined();
    const patched=applyCaliStyleToState(chart,preset);
    expect(patched.symbol).toBe(chart.symbol);
    expect(patched.drawings).toBe(chart.drawings);
    expect(patched.rendererConfig).toMatchObject({theme:{keep:true},chartTypes:{other:{keep:true}}});
    expect(caliStylePatch(preset).rendererConfig).not.toHaveProperty('theme');
    expect(sanitizeCaliStyle({style:'candles'})).toBeUndefined();
  });
  it('round-trips optional style without breaking old templates',()=>{
    const templates=sanitizeIndicatorTemplates({version:1,templates:[{id:'a',name:'a',indicators:{manifest:[],natives:[]},updatedAt:1,caliStyle:{style:'qnext-footprint',settings:{valueAreaPct:200}}},{id:'b',name:'b',indicators:{manifest:[],natives:[]},updatedAt:1}]});
    expect(templates[0]?.caliStyle?.settings.valueAreaPct).toBe(100);
    expect(templates[1]?.caliStyle).toBeUndefined();
  });
});
