import { describe, expect, it } from 'vitest';
import { filterStorageDates } from '../src/storage-date-filter';

const now = new Date('2026-12-12T18:00:00Z');
const rows = [
  { date: '2026-12-13', protected: true },
  { date: '2026-12-12', protected: true },
  { date: '2026-11-13', protected: true },
  { date: '2026-11-12', protected: true },
  { date: '2026-10-01', protected: false },
];
describe('date-wise storage preview', () => {
  it('includes today and the previous 29 UTC days only', () => {
    expect(filterStorageDates(rows, 'recent', '', '', now).rows).toEqual(rows.slice(1, 3));
  });
  it('shows older dates without changing their protection or eligibility', () => {
    expect(filterStorageDates(rows, 'older', '', '', now).rows).toEqual(rows.slice(3));
    expect(rows[3].protected).toBe(true);
  });
  it('supports inclusive bounds, open bounds, and invalid ranges', () => {
    expect(filterStorageDates(rows, 'custom', '2026-11-12', '2026-11-13', now).rows).toEqual(rows.slice(2, 4));
    expect(filterStorageDates(rows, 'custom', '', '2026-11-12', now).rows).toEqual(rows.slice(3));
    expect(filterStorageDates(rows, 'custom', '2026-12-12', '2026-11-12', now)).toEqual({ rows: [], invalidRange: true });
  });
  it('does not hide older rows by default', () => {
    expect(filterStorageDates(rows, 'all', '', '', now).rows).toEqual(rows);
  });
});
