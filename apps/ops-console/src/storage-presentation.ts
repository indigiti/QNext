import type { StorageHealthSnapshot } from './api';
import { filterStorageDates } from './storage-date-filter';

export function formatStorageBytes(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return 'Unavailable';
  if (value < 1000) return `${value} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let amount = value;
  let index = -1;
  do { amount /= 1000; index++; } while (amount >= 1000 && index < units.length - 1);
  return `${amount.toFixed(1)} ${units[index]}`;
}

export function storageEscape(value: string): string {
  return value.replaceAll('&', '&amp;').replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;').replaceAll('"', '&quot;').replaceAll("'", '&#39;');
}

// Pure storage presentation: no network, DOM access or mutation authority.
export function datedStorageMarkup(
  full: Pick<NonNullable<StorageHealthSnapshot['full_inventory']>, 'dated_market_data' | 'complete' | 'stale' | 'dated_market_data_truncated' | 'undated_storage_allocated_bytes'>,
  period: string, from: string, to: string, manual: boolean, now = new Date(),
): string | undefined {
  if (!full.dated_market_data) return undefined;
  const {rows, invalidRange} = filterStorageDates(full.dated_market_data.map(([date, counts]) => ({date, counts})), period, from, to, now);
  const keys = ['core', 'derived', 'raw', 'options', 'recovery', 'archive'];
  const size = (n: number) => formatStorageBytes(n);
  const partial = !full.complete || full.stale || full.dated_market_data_truncated;
  const cutoff = new Date(now.getTime() - 10 * 86400000).toISOString().slice(0, 10);
  return `<p class="muted">All symbols · allocated bytes · ${partial ? 'Partial or stale' : 'Fresh inventory'}. Date labels are UTC partitions, not proof of safe deletion. Unclassified/undated storage files: ${size(full.undated_storage_allocated_bytes ?? 0)}.</p>
    <p>${invalidRange ? 'Invalid date range' : `${rows.length} dates; showing up to 120. Select a narrower date range to see more.`}</p>
    <table class="storage-table"><thead><tr><th>UTC date</th><th>Core</th><th>Other candles</th><th>Raw</th><th>Options</th><th>SYN+ journal</th><th>Archives</th></tr></thead><tbody>
    ${rows.slice(0,120).map(row => `<tr><td>${storageEscape(row.date)}</td>${keys.map(key => `<td>${size(row.counts[key] ?? 0)}${manual && !partial && row.date < cutoff && (row.counts[key] ?? 0) > 0 && (key === 'raw' || key === 'options') ? ` <button type="button" class="danger compact" data-dataset-remove="${key}" data-day="${storageEscape(row.date)}">Remove</button>` : ''}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
}
