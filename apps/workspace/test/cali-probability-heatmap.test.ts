import { expect, it } from 'vitest';
import { probabilityColumns } from '../src/charts/calicells/vela-probability-heatmap';
import type { ResearchReading } from '../src/charts/calicells/readings';

it('plots only available, OHLC-matched empirical values and never bridges a session gap',()=>{
  const start=1800000000000;
  const bars=[{time:start,open:100,high:102,low:99,close:101},
    {time:start+60000,open:100,high:102,low:99,close:101},
    {time:start+3600000,open:100,high:102,low:99,close:101}];
  const reading=(time:number):ResearchReading=>({barTime:time,availableAt:time+1000,
    expectedReturnPct:0.1,reversalProbability:.35,direction:'UP',sampleCount:30,
    testSampleCount:15,brier:.2,horizonBars:1,calibrated:false,
    originOpen:100,originHigh:102,originLow:99,originClose:101});
  const readings=new Map(bars.map(b=>[b.time,reading(b.time)]));
  const result=probabilityColumns(bars,readings,'1m',start+120000);
  expect(result).toEqual([
    {time:start,end:start+60000,levels:[101,.35]},
    {time:start+60000,end:start+120000,levels:[101,.35]},
  ]);
  bars[0]!.close=100;
  expect(probabilityColumns(bars,readings,'1m',start+120000)).toEqual(result.slice(1));
  expect(probabilityColumns(bars,readings,'1D',start+120000)).toEqual([]);
});
