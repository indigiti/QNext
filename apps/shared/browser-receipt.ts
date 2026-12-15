// Browser-local diagnostic evidence only, never authorization or market truth.
const KEY = 'qnext.browser-receipt.v1';
export type BrowserReceipt = {instrument_id:string; timeframe:string; at_ms:number; open_ms:number; dispatch_us:number; next_frame_us?:number};
export function parseBrowserReceipt(raw:string|null, id:string, timeframe:string, now:number): BrowserReceipt|undefined {
  if (!raw || raw.length>1024) return;
  try {
    const r=JSON.parse(raw) as BrowserReceipt;
    if (!r || r.instrument_id!==id || r.timeframe!==timeframe ||
      !Number.isSafeInteger(r.at_ms) || now-r.at_ms>30000 || r.at_ms>now+1000 ||
      !Number.isSafeInteger(r.open_ms) || r.open_ms<=0 || r.open_ms>r.at_ms+5000 ||
      !Number.isFinite(r.dispatch_us) || r.dispatch_us<0 || r.dispatch_us>30000000 ||
      (r.next_frame_us!==undefined && (!Number.isFinite(r.next_frame_us) || r.next_frame_us<0 || r.next_frame_us>30000000))) return;
    return r;
  } catch { return; }
}
let lastWrite=0;
export function recordBrowserReceipt(id:string, timeframe:string, open:number, started:number):void {
  if (typeof document==='undefined' || document.visibilityState!=='visible') return;
  const now=Date.now();
  if (now-lastWrite<5000) return;
  lastWrite=now;
  const r:BrowserReceipt={instrument_id:id,timeframe,at_ms:now,open_ms:open,
    dispatch_us:Math.max(0,Math.round((performance.now()-started)*1000))};
  try { localStorage.setItem(KEY,JSON.stringify(r)); } catch { return; }
  if (typeof requestAnimationFrame==='function') requestAnimationFrame(()=>{
    if (document.visibilityState!=='visible' || Date.now()-now>30000) return;
    try {
      const current=localStorage.getItem(KEY);
      if (current!==JSON.stringify(r)) return;
      r.next_frame_us=Math.max(0,Math.round((performance.now()-started)*1000));
      localStorage.setItem(KEY,JSON.stringify(r));
    } catch { /* diagnostics must not interrupt delivery */ }
  });
}
export function readBrowserReceipt(id:string, timeframe:string, now:number):BrowserReceipt|undefined {
  try {return parseBrowserReceipt(localStorage.getItem(KEY),id,timeframe,now);} catch {return;}
}
