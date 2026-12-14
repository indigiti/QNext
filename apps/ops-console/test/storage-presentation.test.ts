import { describe, expect, it } from 'vitest';
import { datedStorageMarkup, formatStorageBytes, storageEscape } from '../src/storage-presentation';

describe('storage presentation', () => {
  const now = new Date('2026-12-14T00:00:00Z');
  const full = {complete:true, stale:false, dated_market_data:[
    ['2026-11-20', {core:1000, raw:1000, options:2000, recovery:3000}],
  ] as Array<[string,Record<string,number>]>};
  it('retains only eligible optional dataset controls', () => {
    const markup = datedStorageMarkup(full,'all','','',true,now);
    expect(markup).toContain('data-dataset-remove="raw"');
    expect(markup).toContain('data-dataset-remove="options"');
    expect(markup).not.toContain('data-dataset-remove="core"');
    expect(markup).not.toContain('data-dataset-remove="recovery"');
    expect(datedStorageMarkup({...full,stale:true},'all','','',true,now)).not.toContain('data-dataset-remove');
    expect(datedStorageMarkup(full,'all','','',false,now)).not.toContain('data-dataset-remove');
  });
  it('escapes dynamic labels and distinguishes unavailable measurements', () => {
    expect(storageEscape('<unsafe>')).toBe('&lt;unsafe&gt;');
    expect(formatStorageBytes(null)).toBe('Unavailable');
    expect(formatStorageBytes(0)).toBe('0 B');
    expect(formatStorageBytes(1000)).toBe('1.0 KB');
  });
});
