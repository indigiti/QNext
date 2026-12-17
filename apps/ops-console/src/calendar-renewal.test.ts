import { describe, expect, it } from 'vitest';
import { calendarRenewalRows } from './calendar-renewal';

describe('loaded calendar renewal evidence', () => {
  it('retains all four segment gates and does not infer certification from missing data', () => {
    const rows = calendarRenewalRows([{calendar_id:'NSE_EQ',certified_until:'2027-01-01',days_remaining:15,status:'WARNING'}]);
    expect(rows.map(row=>row.state)).toEqual(['WARNING','UNVERIFIED','UNVERIFIED','UNVERIFIED']);
    expect(rows[0]?.detail).toContain('exclusive');
  });
  it('does not accept expired or malformed coverage as certified', () => {
    expect(calendarRenewalRows([{calendar_id:'BSE_FO',certified_until:'2027-01-01',days_remaining:0,status:'CERTIFIED'}])[3]?.state).toBe('EXPIRED');
    expect(calendarRenewalRows([{calendar_id:'BSE_FO',certified_until:'unknown',days_remaining:365,status:'CERTIFIED'}])[3]?.state).toBe('UNVERIFIED');
  });
});
