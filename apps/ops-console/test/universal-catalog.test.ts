import { describe, expect, it } from 'vitest';
import { exchangeCandidates, filterRows, mergeDirectory, marketScopeFor, type DirectoryRow } from '../src/universal-catalog';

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
