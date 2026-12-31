import { registerNativeIndicator, type NativeIndicatorContext, type OHLCV } from '@luxalgo/vela/plugin';

export type SmartZone = {side:'support'|'resistance'; origin:number; confirmed:number; bottom:number; top:number};
const MAX_BARS=500, MAX_ZONES=12;
const valid=(b:OHLCV)=>[b.time,b.open,b.high,b.low,b.close].every(Number.isFinite)&&b.high>=Math.max(b.open,b.close,b.low)&&b.low<=Math.min(b.open,b.close);

// Rule-based volatility adaptation, not online ML or a trade signal. Exclude
// the latest potentially forming candle. Draw only from confirmation time.
export function detectSmartZones(source:readonly OHLCV[]):SmartZone[] {
  const bars=source.slice(Math.max(0,source.length-MAX_BARS-1),-1);
  const zones:SmartZone[]=[];
  for(let i=4;i<bars.length;i++){
    const candle=bars[i]!;
    if(!valid(candle)) continue;
    for(let j=zones.length-1;j>=0;j--){
      const z=zones[j]!;
      if(z.side==='support'?candle.close<z.bottom:candle.close>z.top) zones.splice(j,1);
    }
    const at=i-2, pivot=bars[at]!, window=bars.slice(i-4,i+1);
    if(!window.every(valid)||window.some((b,k)=>k>0&&b.time<=window[k-1]!.time))continue;
    let sum=0,n=0;
    for(let j=Math.max(1,i-13);j<=i;j++){
      const b=bars[j]!,prev=bars[j-1]!;
      if(!valid(b)||!valid(prev))continue;
      sum+=Math.max(b.high-b.low,Math.abs(b.high-prev.close),Math.abs(b.low-prev.close));n++;
    }
    const width=n?sum/n*.35:0;
    if(!Number.isFinite(width)||width<=0)continue;
    const support=window.every((b,j)=>j===2||b.low>pivot.low);
    const resistance=window.every((b,j)=>j===2||b.high<pivot.high);
    if(support&&candle.close>=pivot.low)zones.push({side:'support',origin:pivot.time,confirmed:candle.time,bottom:pivot.low,top:pivot.low+width});
    if(resistance&&candle.close<=pivot.high)zones.push({side:'resistance',origin:pivot.time,confirmed:candle.time,bottom:pivot.high-width,top:pivot.high});
    if(zones.length>MAX_ZONES) zones.splice(0,zones.length-MAX_ZONES);
  }
  return zones;
}

// Cache only the bounded finalized input, never a mutable provider array.
// Historical corrections and rolling window shifts invalidate the cache.
export function createSmartZoneDetector(): (source:readonly OHLCV[])=>SmartZone[] {
  let prior: number[] = [], result: SmartZone[] = [];
  return source=>{
    const start=Math.max(0,source.length-MAX_BARS-1), end=Math.max(0,source.length-1);
    const length=(end-start)*5;
    let same=prior.length===length;
    if(same){
      for(let i=start,j=0;i<end;i++,j+=5){
        const b=source[i]!;
        if(!Object.is(prior[j],b.time)||!Object.is(prior[j+1],b.open)||!Object.is(prior[j+2],b.high)||!Object.is(prior[j+3],b.low)||!Object.is(prior[j+4],b.close)){same=false;break;}
      }
    }
    if(same)return result;
    const next=new Array<number>(length);
    for(let i=start,j=0;i<end;i++,j+=5){
      const b=source[i]!;
      next[j]=b.time;next[j+1]=b.open;next[j+2]=b.high;next[j+3]=b.low;next[j+4]=b.close;
    }
    prior=next;
    result=detectSmartZones(source);
    return result;
  };
}

export function registerSmartZones():void{
  registerNativeIndicator({
    type:'qnext-smart-zones',title:'Smart Zones (experimental, confirmed pivots)',shortTitle:'Smart Zones',paneHint:'price',overlay:true,beta:true,
    inputsSchema:()=>[],defaultInputs:()=>({}),
    create:()=>{
      let ctx:NativeIndicatorContext|undefined,active=false,prior='';
      let detect=createSmartZoneDetector();
      const emit=()=>{
        if(!active||!ctx)return;
        const bars=ctx.bars(),zones=detect(bars);
        const right=bars.at(-2)?.time??0;
        const signature=JSON.stringify([right,zones]);
        if(signature===prior)return;
        prior=signature;
        ctx.emit({boxes:zones.map(z=>({
          id:ctx!.id+':'+z.side+':'+z.origin,paneId:'',xloc:'bar_time',left:z.confirmed,right,top:z.top,bottom:z.bottom,
          extend:'right',bgColor:z.side==='support'?'rgba(22,163,74,.12)':'rgba(220,38,38,.12)',
          borderColor:z.side==='support'?'#16a34a':'#dc2626',borderWidth:1,borderStyle:'solid',
          text:z.side==='support'?'Support':'Resistance',textSize:'tiny',hAlign:'left',vAlign:'center',wrap:false,fontFamily:'default',bold:false,italic:false,overlay:true,
        }))});
      };
      return {start(c){ctx=c;active=true;emit();},onBars:emit,onViewport(){},setInputs(){},suspend(){active=false;},resume(){active=true;prior='';emit();},stop(){active=false;ctx=undefined;prior='';detect=createSmartZoneDetector();}};
    }
  });
}
