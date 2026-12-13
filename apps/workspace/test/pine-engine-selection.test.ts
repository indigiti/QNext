import { describe, expect, it, vi } from 'vitest';
import { PineEngine, PineWorkerEngine } from '@luxalgo/vela-pinets';
import { createQNextPineEngine, resolveQNextPineMode, withConfirmedMtfRecompute } from '../src/pine-engine';

describe('Pine engine selection', () => {
  it('uses the Web Worker by default; invalid configs cannot switch execution mode', () => {
    expect(resolveQNextPineMode(undefined)).toBe('worker');
    expect(resolveQNextPineMode('pine')).toBe('worker');
    expect(createQNextPineEngine(resolveQNextPineMode(undefined))).toBeInstanceOf(PineWorkerEngine);
  });

  it('allows explicitly selecting the in-process engine for parity diagnosis', () => {
    expect(resolveQNextPineMode('main')).toBe('main');
    expect(createQNextPineEngine('main')).toBeInstanceOf(PineEngine);
  });

  it('keeps the same Pine language and streaming capabilities in either engine', () => {
    const engines = [createQNextPineEngine('worker'), createQNextPineEngine('main')];
    for (const engine of engines) {
      expect(engine.language).toBe('pine');
      expect(engine.capabilities.streaming).toBe(true);
      expect(engine.capabilities.inputs).toBe(true);
    }
  });
});


it('coalesces only in-flight preparation for the same exact source and instance', async () => {
  const underlying = new PineEngine();
  const prepare = vi.spyOn(underlying, 'prepare').mockImplementation(async () => ({meta:{title:'test'}} as never));
  const engine = withConfirmedMtfRecompute(underlying);
  const a = engine.prepare('source-a', 'one');
  const b = engine.prepare('source-a', 'one');
  expect(a).toBe(b);
  await Promise.all([a,b,engine.prepare('source-a','two'),engine.prepare('source-b','one')]);
  expect(prepare).toHaveBeenCalledTimes(3);
  await engine.prepare('source-a','one');
  expect(prepare).toHaveBeenCalledTimes(4);
});

it('joins exact concurrent source revisions of one indicator and clears rejected preparations', async () => {
  const underlying = new PineEngine();
  const prepare = vi.spyOn(underlying, 'prepare').mockImplementation(async source => {
    if (source === 'bad') throw new Error('fixture failure');
    return {meta:{title:source}} as never;
  });
  const engine = withConfirmedMtfRecompute(underlying);
  const a = engine.prepare('source-a', 'one');
  const b = engine.prepare('source-b', 'one');
  expect(engine.prepare('source-a', 'one')).toBe(a);
  expect(engine.prepare('source-b', 'one')).toBe(b);
  await Promise.all([a,b]);
  expect(prepare).toHaveBeenCalledTimes(2);
  const failure = engine.prepare('bad', 'one');
  expect(engine.prepare('bad', 'one')).toBe(failure);
  await expect(failure).rejects.toThrow('fixture failure');
  await expect(engine.prepare('bad', 'one')).rejects.toThrow('fixture failure');
  expect(prepare).toHaveBeenCalledTimes(4);
});
