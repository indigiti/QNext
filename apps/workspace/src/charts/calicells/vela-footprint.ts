import { registerChartType, registerRendererLayer, registerNativeIndicator, type RendererLayerArgs, type ChartTypeDefinition } from '@luxalgo/vela/plugin';
import type { QNextProvider } from '../../qnext-provider';
import { paintCaliCells, cellSettings } from './vela-calicells';
import { EMPTY_READINGS, createResearchPoll, fetchResearchReadings, researchStep, sharedRequest, type ResearchHost, type ReadingMap } from './readings';
import { EMPTY_FLOW, parseFlow, createVisibleProfileCache, type Flow, type PriceRow } from './volume-profile';

export const FOOTPRINT_STYLE = 'qnext-footprint';
export const COMBINED_STYLE = 'qnext-calicells-footprint';
const PROFILE_ID = 'qnext-captured-profile';
interface Payload { flow: Flow; readings: ReadingMap }
const EMPTY: Payload = { flow: EMPTY_FLOW, readings: EMPTY_READINGS };
async function fetchFlow(h: ResearchHost, provider: QNextProvider): Promise<Flow> {
  const last = h.bars().at(-1), step = researchStep(h.timeframe);
  if (!last || !step) return EMPTY_FLOW;
  const to = Math.min(Date.now() + 1, last.time + step);
  const from = Math.max(0, last.time - Math.min(step * 119, 3600000-step));
  if (to <= from) return EMPTY_FLOW;
  // The shared key uses the last bar, not Date.now(), to coalesce consumers
  // within the same chart interval.
  return sharedRequest(provider, `flow:${h.symbol}:${step}:${last.time}`, 5000, async signal => {
    try { return parseFlow(await provider.getCapturedOrderFlow(h.symbol, from, to, step, signal)); }
    catch { return EMPTY_FLOW; }
  });
}
const profileSettings: NonNullable<NonNullable<ChartTypeDefinition['settings']>['rows']> = [
  { kind: 'toggle', key: 'showProfile', label: 'Captured volume profile', defval: true },
  { kind: 'toggle', key: 'showDelta', label: 'Known delta', defval: true },
  { kind: 'toggle', key: 'showLevels', label: 'POC / VAH / VAL', defval: true },
  { kind: 'number', key: 'valueAreaPct', label: 'Value area (%)', defval: 70, min: 5, max: 100, step: 5 },
];
const status = (ctx: CanvasRenderingContext2D, args: RendererLayerArgs, text: string, offset: number) => {
  ctx.textAlign = 'left'; ctx.fillStyle = args.theme.textColor; ctx.font = '10px sans-serif';
  ctx.fillText(text, 8, args.bounds.top + offset);
};
// Flow payloads are replaced on each validated poll, not mutated by painters.
// Share the per-bar index across panes; weak keys release old snapshots.
const flowIndexes = new WeakMap<Flow, ReadonlyMap<number, PriceRow[]>>();
function flowIndex(flow: Flow): ReadonlyMap<number, PriceRow[]> {
  let index = flowIndexes.get(flow);
  if (!index) {
    index = new Map(flow.bars.map(bar => [bar.time, bar.rows]));
    flowIndexes.set(flow, index);
  }
  return index;
}
function paintFlow(ctx: CanvasRenderingContext2D, args: RendererLayerArgs, flow: Flow, profileOnly: boolean, settings: Record<string, unknown>, cachedProfile: ReturnType<typeof createVisibleProfileCache>): void {
  const { coords, bounds, scale, bars } = args;
  const range = coords.visibleLogicalRange();
  const byTime = flowIndex(flow);
  const visible: PriceRow[][] = [];
  const proxy = flow.coverage === 'FUTURES_PROXY_ESTIMATED';
  const showCells = !proxy && !profileOnly && coords.pxPerBar() >= 62;
  ctx.save(); ctx.beginPath(); ctx.rect(0,bounds.top,coords.width,bounds.height); ctx.clip();
  ctx.font = '10px sans-serif';
  for (let i=Math.max(0,Math.floor(range.from)); i<=Math.min(bars.length-1,Math.ceil(range.to)); i++) {
    const b = bars[i]!;
    const rows = byTime.get(b.time);
    if (!rows?.length) continue;
    visible.push(rows);
    if (!showCells) continue;
    const x = coords.logicalToX(i);
    let previousY = -Infinity;
    for (const row of rows) {
      const y = coords.priceToY(row.price,scale,bounds);
      if (!Number.isFinite(y) || Math.abs(y-previousY)<11) continue;
      previousY=y;
      ctx.textAlign='right'; ctx.fillStyle='#ef4444'; ctx.fillText(row.sell.toPrecision(3),x-6,y);
      ctx.textAlign='left'; ctx.fillStyle='#22c55e'; ctx.fillText(row.buy.toPrecision(3),x+6,y);
      if (row.unknown>0) { ctx.textAlign='center'; ctx.fillStyle='#a1a1aa'; ctx.fillText('?',x,y); }
    }
  }
  const area = typeof settings.valueAreaPct==='number' && Number.isFinite(settings.valueAreaPct) ? settings.valueAreaPct/100 : 0.7;
  const profile = cachedProfile(visible,area);
  if (proxy) {
    // Independent reference-price inset. Never plot futures price/quantity on
    // the synthetic chart's price scale, and never invent a buy/sell split.
    status(ctx,args,profile?`Futures proxy • ESTIMATED / PARTIAL • ${flow.source_id}`:'Futures proxy unavailable',15);
    if (profile) {
      status(ctx,args,`Observed quantity ${profile.total.toPrecision(5)} • aggressor side unknown`,29);
      if (profileOnly || settings.showProfile!==false) {
        const width=Math.min(220,Math.max(110,coords.width*0.34)), left=Math.max(0,coords.width-width);
        const top=bounds.top+Math.min(55,Math.max(0,bounds.height/5)), maxRows=Math.max(0,Math.min(6,Math.floor((bounds.height-(top-bounds.top)-36)/15)));
        const rows=[...profile.rows].sort((a,b)=>(b.unknown-a.unknown)||(a.price-b.price)).slice(0,maxRows);
        ctx.fillStyle='rgba(100,116,139,.16)';ctx.fillRect(left,top,width,30+rows.length*15);
        ctx.fillStyle=args.theme.textColor;ctx.font='10px sans-serif';ctx.textAlign='left';
        ctx.fillText('Futures price reference (not chart price)',left+4,top+12);
        if(settings.showLevels!==false)ctx.fillText(`POC ${profile.poc.toPrecision(7)}  VA ${profile.val.toPrecision(7)}–${profile.vah.toPrecision(7)}`,left+4,top+25);
        rows.forEach((r,i)=>{
          const y=top+30+i*15;
          ctx.fillStyle='rgba(56,189,248,.22)';ctx.fillRect(left+4,y,(width-8)*r.unknown/profile.max,12);
          ctx.fillStyle=args.theme.textColor;ctx.textAlign='left';ctx.fillText(r.price.toPrecision(7),left+6,y+10);
          ctx.textAlign='right';ctx.fillText(r.unknown.toPrecision(4),left+width-5,y+10);
        });
      }
    }
    ctx.restore();return;
  }
  if (profile && (profileOnly || settings.showProfile!==false)) {
    for (const r of profile.rows) {
      const y=coords.priceToY(r.price,scale,bounds);
      const w=0.18*coords.width*(r.buy+r.sell+r.unknown)/profile.max;
      ctx.fillStyle=r.price===profile.poc?'#d97706':r.price>=profile.val&&r.price<=profile.vah?'rgba(56,189,248,.55)':'rgba(148,163,184,.25)';
      ctx.fillRect(coords.width-w,y-1,w,2);
    }
    if (settings.showLevels!==false) for (const [name,price,color] of [['POC',profile.poc,'#d97706'],['VAH',profile.vah,'#38bdf8'],['VAL',profile.val,'#38bdf8']] as const) {
      const y=coords.priceToY(price,scale,bounds);
      ctx.strokeStyle=color; ctx.setLineDash([4,3]); ctx.beginPath(); ctx.moveTo(0,y); ctx.lineTo(coords.width,y); ctx.stroke(); ctx.setLineDash([]);
      ctx.textAlign='right'; ctx.fillStyle=color; ctx.fillText(name,coords.width-4,y-3);
    }
  }
  status(ctx,args,profile?'Captured OKX executions • PARTIAL • visible range':'Order flow unavailable • actual OHLC only',15);
  if (profile && settings.showDelta!==false) status(ctx,args,`Known delta ${profile.delta.toPrecision(4)} • unknown ${profile.unknown.toPrecision(4)}`,29);
  ctx.restore();
}
function flowEngine(combined: boolean) {
  return createResearchPoll(async (h,provider):Promise<Payload> => {
    const [flow,readings]=await Promise.all([fetchFlow(h,provider),combined?fetchResearchReadings(provider,h.symbol,h.timeframe):Promise.resolve(EMPTY_READINGS)]);
    return {flow,readings};
  },EMPTY,5000);
}
export function registerCapturedFootprint(): void {
  for (const id of [FOOTPRINT_STYLE,COMBINED_STYLE]) {
    const combined=id===COMBINED_STYLE;
    registerChartType({
      id,label:combined?'CaliCells + Footprint (Experimental)':'Footprint (Captured / Partial)',
      tickerModifier:false,basePainting:combined?'none':'candles',
      supports:facts=>facts.ohlc!==false&&(combined||facts.volume!==false),
      settings:{title:'Captured Footprint',rows:[...profileSettings,...(combined?cellSettings:[])]},
      dataEngine:()=>flowEngine(combined),
    });
    registerRendererLayer({
      id,placement:'above-data',
      create:()=> {
        let canvas:HTMLCanvasElement|null=null,ctx:CanvasRenderingContext2D|null=null,painted=false;
        let cachedProfile=createVisibleProfileCache();
        return {
          mount(c){canvas=c;ctx=c.getContext('2d');},
          destroy(){canvas=null;ctx=null;painted=false;cachedProfile=createVisibleProfileCache();},
          render(args){
            if(!canvas||!ctx||(!painted&&args.priceStyle!==id))return;
            const dpr=args.coords.dpr;
            ctx.setTransform(dpr,0,0,dpr,0,0);ctx.clearRect(0,0,canvas.width/dpr,canvas.height/dpr);
            painted=args.priceStyle===id;
            if(!painted)return;
            const data=(args.data as Payload|undefined)??EMPTY;
            if(combined) paintCaliCells(ctx,args,data.readings instanceof Map?data.readings:EMPTY_READINGS,43);
            paintFlow(ctx,args,data.flow??EMPTY_FLOW,false,args.settings,cachedProfile);
          },
        };
      },
    });
  }
  registerNativeIndicator({
    type:PROFILE_ID,title:'QNext Captured Volume Profile (Partial)',shortTitle:'Captured VP',paneHint:'price',overlay:true,beta:true,
    inputsSchema:()=>[
      {key:'valueAreaPct',title:'Value area (%)',type:'int',defval:70,min:5,max:100,step:5},
      {key:'showLevels',title:'POC / VAH / VAL',type:'bool',defval:true},
    ],
    defaultInputs:()=>({valueAreaPct:70,showLevels:true}),
    create:()=>{
      let context:Parameters<ReturnType<Parameters<typeof registerNativeIndicator>[0]['create']>['start']>[0]|undefined;
      let inputs:Record<string,unknown>={},payload:Payload=EMPTY;
      const push=()=>context?.pushData({flow:payload.flow,settings:inputs});
      const engine=flowEngine(false);
      return {
        start(c,v){context=c;inputs=v;c.emit({});engine.start({symbol:c.symbol,timeframe:c.timeframe,live:c.live,data:c.data,bars:()=>c.bars(),pushData:d=>{payload=d as Payload;push();},pushPending:()=>{}});},
        onBars(){},onViewport(){},setInputs(v){inputs=v;push();},
        suspend(){engine.suspend();context?.pushData(null);},
        resume(){engine.resume();},
        stop(){engine.stop();context?.pushData(null);context=undefined;},
      };
    },
  });
  registerRendererLayer({
    id:PROFILE_ID,placement:'above-data',
    create:()=>{
      let canvas:HTMLCanvasElement|null=null,ctx:CanvasRenderingContext2D|null=null;
      let cachedProfile=createVisibleProfileCache();
      return {
        mount(c){canvas=c;ctx=c.getContext('2d');},
        destroy(){canvas=null;ctx=null;cachedProfile=createVisibleProfileCache();},
        render(args){
          if(!canvas||!ctx)return;
          const dpr=args.coords.dpr;
          ctx.setTransform(dpr,0,0,dpr,0,0);ctx.clearRect(0,0,canvas.width/dpr,canvas.height/dpr);
          const d=args.data as {flow:Flow;settings:Record<string,unknown>}|null|undefined;
          if(d)paintFlow(ctx,args,d.flow,true,d.settings,cachedProfile);
        },
      };
    },
  });
}
