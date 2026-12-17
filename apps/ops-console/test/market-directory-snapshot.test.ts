import { expect, it, vi } from 'vitest';
import { loadDirectorySnapshot } from '../src/market-directory-snapshot';
type Source = Parameters<typeof loadDirectorySnapshot>[0];

it('uses shared adapter evidence without fetching the two legacy controls', async()=>{
  const api = {
    feedStatus:vi.fn(async()=>({ok:true,body:{direct_feeds:{feeds:[
      {spec:{adapter:'okx-xperp',instrument_id:'OKX:XAUUSD-XPERP',enabled:false},active:false},
      {spec:{adapter:'okx-linear-swap',instrument_id:'OKX:XAU-USDT-SWAP',enabled:true,record_1s:true},active:true,
        canonical_recording_timeframes:['1s','5s','1m'],history_timeframes:['1m']},
    ]}}})),
    activeMarkets:vi.fn(async()=>({available:['NIFTY'],active:[]})),
    directFeeds:vi.fn(async()=>({version:'v',max_feeds:8,activation:'restart_required',feeds:[]})),
    minuteWatchlist:vi.fn(async()=>({version:'v',max_symbols:12,activation:'restart_required',enabled:true,symbols:[]})),
    okxGold:vi.fn(async()=>({supported:true})),
    okxSwap:vi.fn(async()=>({supported:true})),
  };
  const snapshot=await loadDirectorySnapshot(api as unknown as Source,async()=>[
    {instrument_id:'OKX:XAU-USDT-SWAP',exchange:'OKX'},
    {instrument_id:'OKX:XAUUSD-XPERP',exchange:'OKX'},
  ],false);
  expect(snapshot.rows.symbols.find(x=>x.name==='OKX:XAU-USDT-SWAP')?.detail)
    .toContain('Prepared recording 1s/5s/1m · REST repair 1m');
  expect(snapshot.rows.symbols.find(x=>x.name==='OKX:XAUUSD-XPERP')?.detail).toContain('Not prepared');
  expect(api.okxGold).not.toHaveBeenCalled();
  expect(api.okxSwap).not.toHaveBeenCalled();
  expect(api.minuteWatchlist).not.toHaveBeenCalled();
  expect(snapshot.rows.exchanges.find(x=>x.name==='OKX')?.state).toBe('Configured');
  api.feedStatus.mockRejectedValueOnce(Error('old runtime'));
  await loadDirectorySnapshot(api as unknown as Source,async()=>[],true);
  expect(api.okxGold).toHaveBeenCalledOnce();
  expect(api.okxSwap).toHaveBeenCalledOnce();
  expect(api.minuteWatchlist).toHaveBeenCalledOnce();
});
