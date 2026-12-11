// This is a selection preset for the existing core formation configuration,
// not an independent symbol subscription or a retention policy.
export const CORE_RECORDING_INTERVALS = ['1s', '5s', '1m'] as const;

export function coreRecordingSelection(available: readonly string[], enabled: readonly string[]): string[] | null {
  if (!CORE_RECORDING_INTERVALS.every(interval => available.includes(interval))) return null;
  const selected = new Set<string>([...enabled, ...CORE_RECORDING_INTERVALS]);
  return Array.from(new Set(available.filter(interval => selected.has(interval))));
}
