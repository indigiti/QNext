import { describe, expect, it } from 'vitest';
import { coreRecordingSelection } from '../src/core-recording-profile';

describe('core candle recording preset', () => {
  it('adds canonical intervals while preserving existing choices', () => {
    expect(coreRecordingSelection(['1s', '5s', '15s', '30s', '1m', '5m'], ['15s', '1m', '5m']))
      .toEqual(['1s', '5s', '15s', '1m', '5m']);
  });
  it('is idempotent and keeps the minute recovery lane', () => {
    const available = ['1s', '5s', '1m', '5m'];
    const selection = coreRecordingSelection(available, [])!;
    expect(selection).toEqual(['1s', '5s', '1m']);
    expect(coreRecordingSelection(available, selection)).toEqual(selection);
  });
  it('does not suggest unsupported recording intervals', () => {
    expect(coreRecordingSelection(['5s', '1m'], ['1m'])).toBeNull();
    expect(coreRecordingSelection([], [])).toBeNull();
  });
});
