import type {OpsAPI, InstrumentSearchResult} from './api';

export function installInstrumentSearch(host:HTMLElement, api:OpsAPI):void {
  const panel=document.createElement('details');
  panel.id='indian-instrument-search'; panel.className='direct-feed-editor'; panel.hidden=true;
  panel.innerHTML=`<summary>NSE / BSE — discover instruments</summary><form class="universal-filters"><label>Exchange <select><option>NSE</option><option>BSE</option></select></label><label>Symbol or ISIN <input type="search" required minlength="2" maxlength="50"></label><button>Search</button></form><p role="status" class="muted">Discovery only; no subscriptions or storage activated.</p><div class="universal-table-wrap"><table class="universal-table"><thead><tr><th>Symbol</th><th>Segment</th><th>Provider key</th></tr></thead><tbody></tbody></table></div><div class="universal-tabs"><button type="button" disabled>Previous</button><button type="button" disabled>Next</button></div>`;
  host.append(panel);
  const form=panel.querySelector('form')!, exchange=panel.querySelector('select')!, query=panel.querySelector('input')!, status=panel.querySelector('p')!, body=panel.querySelector('tbody')!;
  const [submit,prev,next]=Array.from(panel.querySelectorAll('button'));
  let request:{exchange:string;query:string}|undefined, page:InstrumentSearchResult['page']|undefined;
  async function load(n:number) {
    if(!request || submit.disabled) return;
    submit.disabled=prev.disabled=next.disabled=true;
    body.replaceChildren(); page=undefined; status.textContent='Searching Upstox…';
    try {
      const result=await api.instrumentSearch(request.exchange,request.query,n);
      page=result.page;
      for(const row of result.instruments){
        const tr=document.createElement('tr');
        for(const value of [row.trading_symbol,row.segment,row.instrument_key]){
          const td=document.createElement('td'); td.textContent=value; tr.append(td);
        }
        body.append(tr);
      }
      status.textContent=page.total_records+' matches · page '+page.page_number+'/'+Math.max(1,page.total_pages)+' · Discovery only';
    } catch(error) {status.textContent=(error as Error).message;}
    finally {submit.disabled=false;prev.disabled=!page||page.page_number<=1;next.disabled=!page||page.page_number>=page.total_pages||page.page_number>=10000;}
  }
  form.onsubmit=e=>{e.preventDefault();if(submit.disabled)return;request={exchange:exchange.value,query:query.value.trim()};void load(1);};
  prev.onclick=()=>{if(page)void load(page.page_number-1);};
  next.onclick=()=>{if(page)void load(page.page_number+1);};
}
