import { describe, expect, it } from 'vitest';
import { addDirectSymbol, availableDirectSymbols, setDirectFeedEnabled } from '../src/direct-feed-editor';
import type { DirectCatalog, DirectFeedConfig } from '../src/api';

const catalog: DirectCatalog = {adapter:'okx-linear-swap', discovered_at:'fixture', instruments:[
  {instrument_id:'OKX:BTC-USDT-SWAP', provider_key:'BTC-USDT-SWAP'},
  {instrument_id:'OKX:ETH-USDT-SWAP', provider_key:'ETH-USDT-SWAP'},
]};
const empty: DirectFeedConfig = {version:'v1', max_feeds:1, feeds:[], activation:'restart_required'};
describe('direct feed editor', () => {
  it('only adds discovered identities, disabled by default', () => {
    expect(addDirectSymbol(empty,catalog,'unknown')).toBe(empty);
    const added = addDirectSymbol(empty,catalog,catalog.instruments[0].instrument_id);
    expect(added.feeds[0]).toMatchObject({enabled:false,record_1s:false});
    expect(added.version).toBe('v1');
    expect(empty.feeds).toEqual([]);
    expect(addDirectSymbol(added,catalog,catalog.instruments[1].instrument_id)).toBe(added);
    expect(availableDirectSymbols(catalog,added,'btc')).toEqual([]);
    expect(availableDirectSymbols(catalog,added,'eth')).toEqual([catalog.instruments[1]]);
  });
});

it('adds explicitly labelled staging candidates with their own adapter and disabled state', () => {
  const combined: DirectCatalog = {...catalog,instruments:[...catalog.instruments,{adapter:'bitunix-perpetual',instrument_id:'BITUNIX:BTCUSDT',provider_key:'BTCUSDT',candidate:true}]};
  const next = addDirectSymbol(empty,combined,'BITUNIX:BTCUSDT');
  expect(next.feeds[0]).toEqual({adapter:'bitunix-perpetual',instrument_id:'BITUNIX:BTCUSDT',provider_key:'BTCUSDT',enabled:false,record_1s:false});
});

it('filters the server catalog by adapter while keeping staging candidates distinct', () => {
  const combined: DirectCatalog = {...catalog,providers:[
    {adapter:'okx-linear-swap',exchange:'OKX',state:'DISCOVERED',count:2},
    {adapter:'bitunix-perpetual',exchange:'BITUNIX',state:'STAGING',count:1},
  ],instruments:[...catalog.instruments,{adapter:'bitunix-perpetual',instrument_id:'BITUNIX:BTCUSDT',provider_key:'BTCUSDT',candidate:true,history_timeframes:['1m']}]};
  expect(availableDirectSymbols(combined,empty,'BTC','bitunix-perpetual')).toEqual([combined.instruments[2]]);
  expect(availableDirectSymbols(combined,empty,'BTC','okx-linear-swap')).toEqual([combined.instruments[0]]);
  expect(addDirectSymbol(empty,combined,'BITUNIX:BTCUSDT').feeds[0].enabled).toBe(false);
});

it('bulk enables only the selected provider and preserves unrelated saved settings', () => {
  const config: DirectFeedConfig = {...empty,max_feeds:8,feeds:[
    {adapter:'okx-linear-swap',instrument_id:'OKX:BTC-USDT-SWAP',provider_key:'BTC-USDT-SWAP',enabled:false,record_1s:true},
    {adapter:'bitunix-perpetual',instrument_id:'BITUNIX:BTCUSDT',provider_key:'BTCUSDT',enabled:false,record_1s:false},
  ]};
  const next = setDirectFeedEnabled(config,true,'bitunix-perpetual');
  expect(next.feeds[0]).toBe(config.feeds[0]);
  expect(next.feeds[1].enabled).toBe(true);
  expect(next.feeds[1].record_1s).toBe(false);
  expect(config.feeds[1].enabled).toBe(false);
  expect(setDirectFeedEnabled(next,true,'bitunix-perpetual')).toBe(next);
  expect(setDirectFeedEnabled(next,true).feeds.every(feed => feed.enabled)).toBe(true);
});
