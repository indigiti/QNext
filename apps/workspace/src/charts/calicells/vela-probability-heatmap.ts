import { defineHeatmap, type HeatmapColumn, type OHLCV } from '@luxalgo/vela/plugin';
import { projectCaliCell } from './model';
import { createReadingEngine, EMPTY_READINGS, researchStep, type ReadingMap } from './readings';

const MAX_COLUMNS = 400;
export function probabilityColumns(bars: readonly OHLCV[], readings: ReadingMap, timeframe: string, cutoff: number): HeatmapColumn[] {
  const step = researchStep(timeframe);
  if (!step) return [];
  const output: HeatmapColumn[] = [];
  for (let i = Math.max(0,bars.length-MAX_COLUMNS); i < bars.length; i++) {
    const bar = bars[i]!;
    const value = projectCaliCell(bar,readings.get(bar.time),cutoff).reversalProbability;
    // No interpolation, invented volume or inferred order-book density.
    // A model cell lives at the actual close, only for its own bar interval.
    const end = Math.min(bar.time+step,bars[i+1]?.time ?? Infinity);
    if (value !== null && Number.isFinite(bar.close) && end > bar.time) {
      output.push({time:bar.time,end,levels:[bar.close,value]});
    }
  }
  return output;
}

export function registerCaliProbabilityHeatmap(): void {
  defineHeatmap({
    type:'qnext-cali-probability',
    title:'CaliCells reversal probability (empirical / uncalibrated)',
    shortTitle:'Cali probability',
    pane:'price',
    placement:'behind',
    grid:{maxColumns:MAX_COLUMNS,bucket:'last',aggregate:'last'},
    view:{
      backend:'auto',mark:'tiles',opacity:.7,gap:1,hover:'readout',
      scale:{palette:['rgba(34,197,94,0.1)','#f59e0b','#ef4444'],min:0,max:1},
      format:value=>(100*value).toFixed(1)+'%',
      colorbar:{title:'Empirical reversal probability'},
    },
    source(ctx) {
      let readings:ReadingMap=EMPTY_READINGS;
      let active=true, prior:HeatmapColumn[]=[];
      let rowStep=0;
      const engine=createReadingEngine();
      const render=()=>{
        if (!active) return;
        const bars=ctx.bars();
        const last=bars.at(-1)?.close;
        if (!last || !Number.isFinite(last) || last<=0 || !researchStep(ctx.timeframe)) {
          ctx.grid.clear(); prior=[]; rowStep=0; return;
        }
        // Stable coarse lattice over positive prices; changes only when the
        // price crosses a decade. One sparse cell per verified reading.
        const wanted=Math.max(1e-8,10**Math.floor(Math.log10(last*0.0005)));
        const columns=probabilityColumns(bars,readings,ctx.timeframe,Date.now());
        const same=wanted===rowStep && columns.length===prior.length && columns.every((c,i)=>{
          const p=prior[i]!;
          return c.time===p.time && c.end===p.end && c.levels?.[0]===p.levels?.[0] && c.levels?.[1]===p.levels?.[1];
        });
        if (same) return;
        if (wanted!==rowStep) {ctx.grid.setRows({step:wanted});rowStep=wanted;}
        // Replace on any removed/changed reading so a revised origin candle
        // cannot keep its old probability. Grid/painter are bounded.
        ctx.grid.set(columns);
        prior=columns;
      };
      engine.start({symbol:ctx.symbol,timeframe:ctx.timeframe,live:ctx.live,data:ctx.data,
        bars:()=>ctx.bars(),pushData:data=>{readings=data instanceof Map?data:EMPTY_READINGS;render();},pushPending:()=>{}});
      return {
        onBars:render,
        suspend(){active=false;engine.suspend();},
        resume(){active=true;engine.resume();render();},
        stop(){active=false;engine.stop();prior=[];readings=EMPTY_READINGS;},
      };
    },
  });
}
