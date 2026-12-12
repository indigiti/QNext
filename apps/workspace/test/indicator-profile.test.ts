import { describe, expect, it, vi } from 'vitest';
import { IndicatorProfile } from '../src/indicator-profile';
import { QNextIndicatorEngine } from '../src/qnext-indicator-engine';

describe('bounded indicator profile', () => {
  it('counts preparation and model delivery without changing session behavior', async () => {
    let clock = 0;
    const profile = new IndicatorProfile(() => ++clock);
    const engine = profile.wrap(new QNextIndicatorEngine(), 'qnext');
    const prepared = await engine.prepare(JSON.stringify({schema:'QNEXT.INDICATOR/1',id:'adaptive-ema-qalg',name:'EMA',kind:'adaptive-ema-qalg'}), 'profile');
    const bars = [{time:1,open:10,high:11,low:9,close:10}];
    const handlers = {onModel:vi.fn(), onDone:vi.fn()};
    const session = engine.execute({prepared,market:{symbol:'NIFTY',timeframe:'5s'},bars,mode:'static'},handlers);
    expect(handlers.onModel).toHaveBeenCalledTimes(1);
    expect(handlers.onDone).toHaveBeenCalledTimes(1);
    expect(profile.snapshot().qnext).toMatchObject({sessions:1,models:1,prepare:{count:1},firstModel:{count:1},modelDelivery:{count:1}});
    expect(profile.snapshot().pine.sessions).toBe(0);
    session.stop();
  });
});
