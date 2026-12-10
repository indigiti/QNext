import { describe, expect, it } from 'vitest';
import * as workspace from '../src/theme';
import * as admin from '../../ops-console/src/theme';
import * as shared from '../../shared/theme';

describe('shared theme contract', () => {
  it('both applications re-export the same implementation', () => {
    expect(Object.keys(workspace).sort()).toEqual(Object.keys(shared).sort());
    expect(Object.keys(admin).sort()).toEqual(Object.keys(shared).sort());
    for (const key of Object.keys(shared) as (keyof typeof shared)[]) {
      expect(workspace[key]).toBe(shared[key]);
      expect(admin[key]).toBe(shared[key]);
    }
  });
});
