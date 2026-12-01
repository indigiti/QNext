import { describe, expect, it } from 'vitest';
import { parseResearchReadings, researchStep } from '../src/charts/calicells/readings';
import { buildVisibleProfile, parseFlow } from '../src/charts/calicells/volume-profile';

describe('research data contract', () => {
  const row = {barTime:1000,availableAt:2000,expectedReturnPct:1,reversalProbability:0.3,direction:'UP',sampleCount:30,testSampleCount:15,brier:0.2,calibrated:false,originOpen:100,originHigh:105,originLow:95,originClose:101,horizonBars:5};
  const parse = (readings: unknown[]) => parseResearchReadings({schema:'QNEXT.CALICELLS.RESEARCH/1',readings},3000);
  it('rejects future data and fabricated/insufficient evidence',()=>{
    expect(parse([row]).size).toBe(1);
    expect(parse([{...row,availableAt:4000},{...row,sampleCount:29},{...row,calibrated:true},{...row,reversalProbability:1.5}]).size).toBe(0);
    expect(researchStep('15S')).toBe(15000);
    expect(researchStep('1')).toBe(60000);
  });
  it('conserves captured volume and unknown side',()=>{
    const rows=[{price:100,buy:4,sell:2,unknown:1},{price:101,buy:1,sell:1,unknown:0},{price:100,buy:1,sell:0,unknown:0}];
    const p=buildVisibleProfile(rows,0.7)!;
    expect(p.total).toBe(10);expect(p.delta).toBe(3);expect(p.unknown).toBe(1);
    expect(p.poc).toBe(100);expect(p.val).toBe(100);expect(p.vah).toBe(100);
    expect(parseFlow({coverage:'CAPTURED_PARTIAL',bars:[{time:1,rows}]}).bars).toHaveLength(1);
    expect(parseFlow({coverage:'CAPTURED_PARTIAL',bars:[{time:1,rows:[{...rows[0],buy:-1}]}]}).bars).toHaveLength(0);
    expect(parseFlow({coverage:'FUTURES_PROXY_ESTIMATED',source_id:'FUT',bars:[{time:1,rows}]}).bars).toHaveLength(0);
    expect(parseFlow({coverage:'FUTURES_PROXY_ESTIMATED',source_id:'FUT',bars:[{time:1,rows:[{price:100,buy:0,sell:0,unknown:5}]}]}).source_id).toBe('FUT');
  });
});
