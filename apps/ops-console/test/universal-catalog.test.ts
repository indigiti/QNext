import { describe, expect, it } from 'vitest';
import { exchangeCandidates, filterRows, mergeDirectory, type DirectoryRow } from '../src/universal-catalog';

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
  it('filters by search and category without changing readiness', () => {
    expect(filterRows([candidate],' okx ','Crypto API')).toEqual([candidate]);
    expect(filterRows([candidate],'okx','Traditional')).toEqual([]);
  });
});
