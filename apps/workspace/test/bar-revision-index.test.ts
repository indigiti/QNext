import { describe, expect, it } from 'vitest';
import { BarRevisionIndex } from '../src/bar-revision-index';

describe('exact bounded candle revisions', () => {
  it('finds the first historical revision across appends, replacements, and truncation', () => {
    const index = new BarRevisionIndex(128);
    const bars = Array.from({length:100},(_,i)=>({time:i,open:1,high:2,low:0,close:1,volume:1}));
    index.capture(bars);
    expect(index.prefix(bars)).toBe(100);
    const bytes = index.capacityBytes;
    bars[8]!.volume = 2;
    expect(index.prefix(bars)).toBe(100); // native formula ignores volume
    bars[9]!.close = 1.5;
    expect(index.prefix(bars)).toBe(9);
    index.capture(bars,9);
    bars.push({...bars[99]!,time:100});
    expect(index.prefix(bars)).toBe(100);
    index.capture(bars,100);
    expect(index.prefix(bars)).toBe(101);
    expect(index.capacityBytes).toBeLessThanOrEqual(128*5*8);
    expect(index.capacityBytes).toBeGreaterThanOrEqual(bytes);
    bars.length = 80;
    expect(index.prefix(bars)).toBe(80);
    index.capture(bars,80);
    expect(index.length).toBe(80);
    index.clear();
    expect(index.capacityBytes).toBe(0);
  });

  it('preserves missing volume, NaN and signed zero for Pine correction detection', () => {
    const index = new BarRevisionIndex(4,true);
    const bars = [{time:1,open:0,high:1,low:0,close:1,volume:undefined as number|undefined}];
    index.capture(bars);
    bars[0]!.volume = NaN;
    expect(index.prefix(bars)).toBe(0);
    index.capture(bars);
    expect(index.prefix(bars)).toBe(1);
    bars[0]!.open = -0;
    expect(index.prefix(bars)).toBe(0);
    index.capture(bars);
    bars.push(...Array.from({length:4},(_,i)=>({...bars[0]!,time:i+2})));
    expect(index.prefix(bars)).toBe(0);
    index.capture(bars);
    expect(index.length).toBe(0);
    expect(index.capacityBytes).toBe(0);
  });
});

it('uses the fenced append tail without scanning earlier bars and falls back for shifted windows', () => {
  const make = (time: number) => ({time, open: 1, high: 2, low: 1, close: 2, volume: 3});
  const bars = Array.from({length: 1000}, (_, i) => make(i + 1));
  const index = new BarRevisionIndex(2000, true);
  index.capture(bars);
  const appended = [...bars, make(1001)];
  expect(index.fencedTailPrefix(appended)).toBe(1000);
  appended[999] = {...appended[999]!, volume: 4};
  expect(index.fencedTailPrefix(appended)).toBe(999);
  const shifted = appended.slice(1);
  expect(index.fencedTailPrefix(shifted)).toBe(0);
  index.capture(appended, 999);
  expect(index.prefix(appended)).toBe(1001);
});

it('supports a fenced closed prefix without including the forming candle', () => {
  const bars = Array.from({length: 10}, (_, i) => ({time:i+1,open:1,high:2,low:0,close:1,volume:1}));
  const index = new BarRevisionIndex(20, true);
  index.capture(bars, 0, 9);
  bars.push({...bars[9]!, time:11});
  expect(index.fencedTailPrefix(bars, 10)).toBe(9);
  bars[8]!.volume = 5;
  expect(index.fencedTailPrefix(bars, 10)).toBe(8);
  index.capture(bars, 8, 10);
  bars[10]!.volume = 99;
  expect(index.fencedTailPrefix(bars, 10)).toBe(10);
  expect(index.fencedTailPrefix(bars.slice(1), 9)).toBe(0);
});
