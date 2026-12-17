import type { CalendarExpiryEvidence } from './system-flow-model';

const segments = ['NSE_EQ','NSE_FO','BSE_EQ','BSE_FO'] as const;
const states = ['CERTIFIED','RENEWAL_DUE','WARNING','CRITICAL','EXPIRED'];

/** Loaded runtime evidence, never the saved future policy or inferred holidays. */
export function calendarRenewalRows(evidence?: readonly CalendarExpiryEvidence[]) {
  return segments.map(id => {
    const row = evidence?.find(item => item.calendar_id === id);
    if (!row || !Number.isInteger(row.days_remaining) || !row.certified_until ||
        !/^\d{4}-\d{2}-\d{2}$/.test(row.certified_until) || !states.includes(row.status ?? '')) {
      return {id,state:'UNVERIFIED',detail:'Loaded coverage unavailable'};
    }
    const days = row.days_remaining!;
    const state = days <= 0 || row.status === 'EXPIRED' ? 'EXPIRED' :
      row.status === 'CRITICAL' || days <= 7 ? 'CRITICAL' :
      row.status === 'WARNING' || days <= 30 ? 'WARNING' :
      row.status === 'RENEWAL_DUE' ? 'RENEWAL_DUE' : 'CERTIFIED';
    return {id,state,detail:row.certified_until + ' exclusive · ' + days + 'd remaining'};
  });
}
