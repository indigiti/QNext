import { describe, expect, it } from 'vitest';
import { exchangeCandidates, filterRows, mergeDirectory, marketScopeFor, configuredSymbolRows, directDirectoryEvidence, savedDirectDirectoryEvidence, registeredSymbolRoute, type DirectoryRow } from '../src/universal-catalog';

describe('universal catalog safety', () => {
  const candidate: DirectoryRow = {name:'OKX',family:'Crypto API',detail:'Not certified',state:'Candidate'};
  it('contains the intended traditional and crypto candidates without duplicates', () => {
    const names = exchangeCandidates.map(row => row.name.toLowerCase());
    expect(names).toContain('nse');
    expect(names).toContain('bse');
    expect(names).toContain('bitunix');
    expect(names).toContain('okx');
    expect(new Set(names).size).toBe(names.length);
  });
  it('uses evidence instead of candidate claims and retains unrelated candidates', () => {
    const extra: DirectoryRow = {...candidate,name:'Bitunix'};
    const evidence: DirectoryRow = {...candidate,state:'Configured',detail:'Deployed control',route:'market'};
    expect(mergeDirectory([candidate,extra],[evidence])).toEqual([evidence,extra]);
    expect(mergeDirectory([candidate],[])[0].state).toBe('Candidate');
  });
  it('keeps candidate rows out of the operational view without hiding configured entries', () => {
    const configured: DirectoryRow = {...candidate, state:'Configured'};
    expect(filterRows([candidate,configured], '', 'All', false)).toEqual([configured]);
    expect(filterRows([candidate,configured], '', 'All', true)).toEqual([candidate,configured]);
    expect(marketScopeFor('NSE', 'historical_1m')).toBe('nse-minute');
    expect(marketScopeFor('BSE')).toBe('india');
    expect(marketScopeFor('OKX')).toBe('other');
  });
  it('filters by search and category without changing readiness', () => {
    expect(filterRows([candidate],' okx ','Crypto API')).toEqual([candidate]);
    expect(filterRows([candidate],'okx','Traditional')).toEqual([]);
  });
});


it('lists saved disabled symbols, and does not treat desired state as runtime registration', () => {
  const rows = configuredSymbolRows([{name:'OKX:BTC-USDT-SWAP',family:'OKX',state:'Registered',detail:'stream'}],
    {version:'v',max_feeds:8,activation:'restart_required',feeds:[
      {adapter:'okx-linear-swap',instrument_id:'OKX:BTC-USDT-SWAP',provider_key:'BTC-USDT-SWAP',enabled:false,record_1s:false},
      {adapter:'okx-linear-swap',instrument_id:'OKX:ETH-USDT-SWAP',provider_key:'ETH-USDT-SWAP',enabled:true,record_1s:true}]},
    {version:'v',max_symbols:12,activation:'restart_required',enabled:false,symbols:[{symbol:'RELIANCE',name:'Reliance',provider_key:'BSE_EQ|123'}]});
  expect(rows).toHaveLength(3);
  expect(rows.find(x=>x.name==='OKX:BTC-USDT-SWAP')).toMatchObject({state:'Registered',detail:'stream · Saved OFF · 1s OFF',route:'direct-editor'});
  expect(rows.find(x=>x.name==='OKX:ETH-USDT-SWAP')).toMatchObject({state:'Configured',route:'direct-editor'});
  expect(rows.find(x=>x.name==='BSE:RELIANCE')).toMatchObject({state:'Configured',route:'minute-editor'});
});

it('keeps individually disabled Indian symbols visible independently of the global switch', () => {
  const rows = configuredSymbolRows([],undefined,{version:'v',max_symbols:12,activation:'restart_required',enabled:true,symbols:[
    {symbol:'RELIANCE',name:'NSE',provider_key:'NSE_EQ|123'},
    {symbol:'RELIANCE',name:'BSE',provider_key:'BSE_EQ|123',disabled:true}]});
  expect(rows.find(x=>x.name==='NSE:RELIANCE')?.detail).toBe('1m · Saved ON');
  expect(rows.find(x=>x.name==='BSE:RELIANCE')?.detail).toBe('1m · Saved OFF');
});

it('reports configured direct providers even before any quote telemetry', () => {
  const result = directDirectoryEvidence([
    {spec:{adapter:'bitunix',instrument_id:'BITUNIX:BTCUSDT',enabled:true},active:false},
    {spec:{adapter:'bitunix',instrument_id:'BITUNIX:ETHUSDT',enabled:false},active:false}
  ]);
  expect(result.exchanges[0]).toMatchObject({name:'BITUNIX',state:'Configured',detail:'0/1 prepared · 2 configured; live health separate'});
  expect(result.providers[0]?.family).toBe('Data provider');
});

it('does not conflate an exchange with its independent data provider', () => {
  const result = directDirectoryEvidence([
    {spec:{adapter:'test-adapter',instrument_id:'EXCHANGE:ABC',enabled:true},
      provider:'provider-a',exchange:'EXCHANGE',active:true},
    {spec:{adapter:'test-adapter',instrument_id:'EXCHANGE:DEF',enabled:true},
      provider:'provider-b',exchange:'EXCHANGE',active:true},
  ]);
  expect(result.exchanges.map(row=>row.name)).toEqual(['EXCHANGE']);
  expect(result.providers.map(row=>row.name)).toEqual(['PROVIDER-A','PROVIDER-B']);
});

it('routes registered direct instruments by evidence, not by exchange-specific names', () => {
  const direct = new Set(['CUSTOM:XYZ', 'NSE:OTHER']);
  expect(registeredSymbolRoute('CUSTOM:XYZ', 'CUSTOM', undefined, direct)).toEqual({route:'direct-editor',scope:'other'});
  expect(registeredSymbolRoute('NSE:OTHER', 'NSE', undefined, direct)).toEqual({route:'direct-editor',scope:'other'});
  expect(registeredSymbolRoute('NSE:RELIANCE', 'NSE', 'historical_1m', direct)).toEqual({route:'minute-editor',scope:'nse-minute'});
  expect(registeredSymbolRoute('OKX:XAUUSD-XPERP', 'OKX', undefined, direct)).toEqual({route:'market',scope:'other'});
});

it('retains configured provider management evidence when quotes are observed', () => {
  const configured: DirectoryRow = {name:'CUSTOM',family:'Data provider',state:'Configured',detail:'2 prepared',route:'settings'};
  const observed: DirectoryRow = {name:'custom',family:'Data provider',state:'Observed',detail:'Quotes observed'};
  expect(mergeDirectory([configured],[observed])).toEqual([{...configured,detail:'2 prepared · Quotes observed'}]);
});


it('preserves management and telemetry evidence in either order without duplicating details', () => {
  const configured: DirectoryRow = {name:'CUSTOM',family:'Data provider',state:'Configured',detail:'Saved settings',route:'settings'};
  const observed: DirectoryRow = {name:'custom',family:'Data provider',state:'Observed',detail:'Quotes observed'};
  const expected = [{...configured,detail:'Saved settings · Quotes observed'}];
  expect(mergeDirectory([observed],[configured])).toEqual(expected);
  expect(mergeDirectory(expected,[configured,observed])).toEqual(expected);
});

it('shows saved disabled direct adapters even when the runtime has no registered feeds', () => {
  const saved = savedDirectDirectoryEvidence({version:'v',max_feeds:8,activation:'restart_required',feeds:[
    {adapter:'bitunix-perpetual',instrument_id:'BITUNIX:BTCUSDT',provider_key:'BTCUSDT',enabled:false,record_1s:false},
  ]});
  expect(saved.exchanges[0]).toMatchObject({name:'BITUNIX',state:'Configured',detail:'0 enabled in saved settings · 1 configured; runtime not asserted'});
  expect(saved.providers[0]).toMatchObject({name:'BITUNIX',state:'Configured',route:'direct-editor'});
  expect(saved.exchanges[0]?.route).toBe('direct-editor');
});

it('preserves directory filtering for blank and case-insensitive queries', () => {
  const rows = [
    {name:'NSE', family:'Traditional', detail:'Core market', state:'Configured' as const},
    {name:'OKX', family:'Crypto API', detail:'Saved settings', state:'Configured' as const},
    {name:'Other', family:'Crypto API', detail:'Unverified', state:'Candidate' as const},
  ];
  expect(filterRows(rows,'  ','All',false)).toEqual(rows.slice(0,2));
  expect(filterRows(rows,' SAVED ','Crypto API')).toEqual([rows[1]]);
  expect(filterRows(rows,'configured','Traditional')).toEqual([rows[0]]);
  expect(filterRows(rows,'unverified','All',false)).toEqual([]);
});
