import type { ChartState } from '@luxalgo/vela/workspace';

const styles = ['qnext-calicells','qnext-footprint','qnext-calicells-footprint'] as const;
type Style = typeof styles[number];
type Values = Record<string, boolean | number>;
export interface CaliStylePreset { style: Style; settings: Values }
const record = (v: unknown): v is Record<string, unknown> => typeof v==='object'&&v!==null&&!Array.isArray(v);
export function sanitizeCaliStyle(value: unknown): CaliStylePreset | undefined {
  if (!record(value) || !styles.includes(value.style as Style)) return undefined;
  const style=value.style as Style, v=record(value.settings)?value.settings:{};
  const settings:Values={};
  const toggle=(key:string)=>{settings[key]=typeof v[key]==='boolean'?v[key] as boolean:true;};
  const num=(key:string,def:number,min:number,max:number)=>{settings[key]=typeof v[key]==='number'&&Number.isFinite(v[key])?Math.max(min,Math.min(max,v[key] as number)):def;};
  if (style!=='qnext-footprint') {num('cellOpacity',95,10,100);toggle('showStatus');}
  if (style!=='qnext-calicells') {toggle('showProfile');toggle('showDelta');toggle('showLevels');num('valueAreaPct',70,5,100);}
  return {style,settings};
}
export function captureCaliStyle(chart: ChartState | undefined): CaliStylePreset | undefined {
  if (!chart) return undefined;
  const config=record(chart.rendererConfig)?chart.rendererConfig:{};
  const types=record(config.chartTypes)?config.chartTypes:{};
  return sanitizeCaliStyle({style:chart.priceStyle,settings:chart.priceStyle?types[chart.priceStyle]:undefined});
}
export function caliStylePatch(preset: CaliStylePreset): Pick<ChartState,'priceStyle'|'rendererConfig'> {
  return {priceStyle:preset.style,rendererConfig:{chartTypes:{[preset.style]:{...preset.settings}}}};
}
export function applyCaliStyleToState(chart: ChartState, preset: CaliStylePreset): ChartState {
  const config=record(chart.rendererConfig)?chart.rendererConfig:{};
  const types=record(config.chartTypes)?config.chartTypes:{};
  const prior=types[preset.style];
  return {...chart,priceStyle:preset.style,rendererConfig:{...config,chartTypes:{...types,[preset.style]:{...(record(prior)?prior:{}),...preset.settings}}}};
}
