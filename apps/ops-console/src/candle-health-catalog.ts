export type CandleHealthInstrument = { instrument_id: string; ticker: string; type?: string; synthetic?: boolean; data_mode?: string; timezone?: string; calendar_id?: string; description?: string };

// Explicit streaming capability takes precedence; preserve older index catalogs.
export function supportsFiveSecondHealth(item: CandleHealthInstrument): boolean {
  const mode = item.data_mode?.trim().toLowerCase();
  if (mode) return mode === 'stream';
  return (item.type ?? '').toLowerCase().includes('index') ||
    (item.synthetic === true && item.ticker.toUpperCase().includes('SYN'));
}
