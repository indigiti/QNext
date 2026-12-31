import {expect,it} from 'vitest';
import {createSmartZoneDetector,detectSmartZones} from '../src/charts/smart-zones';
it('detects only after two closed right candles, ignores forming and invalidates on a closed break',()=>{
  const bars=[10,9,6,8,9,10].map((close,i)=>({time:1000*(i+1),open:close,close,high:close+1,low:close-1}));
  expect(detectSmartZones(bars.slice(0,5)).filter(z=>z.side==='support')).toHaveLength(0);
  const zones=detectSmartZones(bars).filter(z=>z.side==='support');
  expect(zones).toHaveLength(1);
  expect(zones[0]).toMatchObject({origin:3000,confirmed:5000,bottom:5});
  bars[5]={time:6000,open:4,close:4,low:3,high:5};
  expect(detectSmartZones(bars)).toEqual(zones);
  bars.push({time:7000,open:5,close:5,low:4,high:6});
  expect(detectSmartZones(bars).filter(z=>z.side==='support')).toHaveLength(0);
});

it('reuses unchanged finalized input but invalidates on in-place historical correction',()=>{
  const bars=[10,9,6,8,9,10].map((close,i)=>({time:1000*(i+1),open:close,close,high:close+1,low:close-1}));
  const detect=createSmartZoneDetector(), first=detect(bars);
  expect(first).toEqual(detectSmartZones(bars));
  bars[5]!.close=11;
  expect(detect(bars)).toBe(first);
  bars[2]!.low=8;
  const corrected=detect(bars);
  expect(corrected).not.toBe(first);
  expect(corrected).toEqual(detectSmartZones(bars));
  bars.push({time:7000,open:10,close:10,high:11,low:9});
  expect(detect(bars)).toEqual(detectSmartZones(bars));
});
