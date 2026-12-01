import { registerNativeIndicator, type NativeIndicatorContext } from '@luxalgo/vela/plugin';
import { createReadingEngine, EMPTY_READINGS, type ReadingMap } from './readings';
import { projectCaliCell } from './model';

export function registerCaliTrend(): void {
  registerNativeIndicator({
    type: 'qnext-calitrend', title: 'QNext CaliTrend (Empirical Research)', shortTitle: 'CaliTrend', paneHint: 'new', overlay: false, beta: true,
    inputsSchema: () => [], defaultInputs: () => ({}),
    create: () => {
      let ctx: NativeIndicatorContext | undefined, readings: ReadingMap = EMPTY_READINGS, key = '', active = false;
      const engine = createReadingEngine();
      const emit = () => {
        if (!ctx || !active) return;
        const bars = ctx.bars(), now = Date.now(), id = ctx.id;
        key = `${bars.length}:${bars[0]?.time}:${bars.at(-1)?.time}`;
        ctx.emit({ series: [{
          id: id + ':trend', title: 'Signed continuation score', paneId: '', kind: 'histogram',
          style: { color:'#38bdf8',width:1,lineStyle:'solid',base:0 },
          points: bars.map(b => {
            const r=readings.get(b.time), valid=projectCaliCell(b,r,now).reversalProbability;
            const value=r&&valid!==null?(r.direction==='UP'?1:-1)*100*(1-valid):null;
            return {time:b.time,value,...(value===null?{}:{color:value>=0?'#16a34a':'#dc2626'})};
          }),
        }] });
      };
      return {
        start(c){ctx=c;active=true;emit();engine.start({symbol:c.symbol,timeframe:c.timeframe,live:c.live,data:c.data,bars:()=>c.bars(),pushData:d=>{readings=d instanceof Map?d:EMPTY_READINGS;emit();},pushPending:()=>{}});},
        onBars(){if(ctx&&active){const b=ctx.bars();if(key!==`${b.length}:${b[0]?.time}:${b.at(-1)?.time}`)emit();}},
        onViewport(){},setInputs(){},suspend(){active=false;engine.suspend();},
        resume(){active=true;engine.resume();emit();},
        stop(){active=false;engine.stop();ctx=undefined;readings=EMPTY_READINGS;},
      };
    },
  });
}
