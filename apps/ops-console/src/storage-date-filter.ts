export function filterStorageDates<T extends { date: string }>(
  rows: readonly T[],
  period: string,
  from: string,
  to: string,
  now = new Date(),
): { rows: T[]; invalidRange: boolean } {
  const cutoff = new Date(now.getTime());
  cutoff.setUTCDate(cutoff.getUTCDate() - 29);
  const cutoffDay = cutoff.toISOString().slice(0, 10);
  const invalidRange = period === 'custom' && !!from && !!to && from > to;
  if (invalidRange) return { rows: [], invalidRange };
  return {
    invalidRange,
    rows: rows.filter(day => {
      if (period === 'recent') return day.date >= cutoffDay && day.date <= now.toISOString().slice(0, 10);
      if (period === 'older') return day.date < cutoffDay;
      if (period === 'custom') return (!from || day.date >= from) && (!to || day.date <= to);
      return true;
    }),
  };
}
