import { afterEach, describe, expect, it, vi } from 'vitest';
import type { VelaWorkspace } from '@luxalgo/vela/workspace';
import { installVelaPanHistory } from '../src/charts/vela-history';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function workspaceHarness() {
  const listeners = new Map<string, (value: unknown) => void>();
  const chart = {
    market: { bars: 1500, symbol: 'NIFTY-SYN+', timeframe: '5s' },
    replay: { bounds: null as { first: number; last: number } | null, state: { active: false } },
    getVisibleRange: vi.fn(() => null as { from: number; to: number } | null),
    setMarket: vi.fn(async (_change: { bars: number }) => undefined),
    on: vi.fn((event: string, handler: (value: unknown) => void) => {
      listeners.set(event, handler);
      return () => listeners.delete(event);
    }),
  };
  const workspace = {
    chart,
    cells: () => [{ chart }],
    on: vi.fn(() => () => undefined),
  };
  return { workspace: workspace as unknown as VelaWorkspace, chart, listeners };
}

describe('Vela viewport stability integration', () => {
  it('does not register a second tab-focus recovery handler on top of Vela native gap healing', () => {
    const documentMock = {
      visibilityState: 'visible',
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    };
    const windowMock = { addEventListener: vi.fn(), removeEventListener: vi.fn() };
    vi.stubGlobal('document', documentMock);
    vi.stubGlobal('window', windowMock);
    const { workspace, chart } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);

    expect(documentMock.addEventListener).not.toHaveBeenCalled();
    expect(windowMock.addEventListener).not.toHaveBeenCalled();
    expect(chart.setMarket).not.toHaveBeenCalled();
    dispose();
  });

  it('extends older history without passing a lossy visible-range snapshot', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);
    const emit = (event: string, payload: unknown) => {
      const listener = listeners.get(event);
      expect(listener).toBeDefined();
      listener?.(payload);
    };
    emit('history:complete', { oldestTime: 1000, barsLoaded: 1500, reason: 'depth' });
    emit('viewport:changed', { from: 1700, to: 2700 });
    emit('viewport:changed', { from: 1100, to: 2100 });
    vi.advanceTimersByTime(150);

    expect(chart.setMarket).toHaveBeenCalledTimes(1);
    expect(chart.setMarket).toHaveBeenCalledWith({ bars: 3000 });
    dispose();
  });
  it('recovers the loaded edge when the initial completion event was missed', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    chart.replay.bounds = { first: 1000, last: 3000 };
    chart.getVisibleRange.mockReturnValue({ from: 1700, to: 2700 });
    const dispose = installVelaPanHistory(workspace);
    listeners.get('viewport:changed')?.({ from: 1100, to: 2100 });
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).toHaveBeenCalledWith({ bars: 3000 });
    dispose();
  });

  it('retries a failed extension after cooldown without a market switch', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);
    const emit = (event: string, value: unknown) => listeners.get(event)?.(value);
    emit('history:complete', { oldestTime: 1000, barsLoaded: 1500, reason: 'depth' });
    emit('viewport:changed', { from: 1700, to: 2700 });
    emit('viewport:changed', { from: 1100, to: 2100 });
    vi.advanceTimersByTime(150);
    emit('history:complete', { oldestTime: 1000, barsLoaded: 1500, reason: 'aborted' });
    emit('viewport:changed', { from: 1000, to: 2000 });
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(5000);
    emit('viewport:changed', { from: 900, to: 1900 });
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).toHaveBeenCalledTimes(2);
    expect(chart.setMarket).toHaveBeenLastCalledWith({ bars: 4500 });
    dispose();
  });

  it('coalesces continuous panning instead of postponing the request', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);
    listeners.get('history:complete')?.({ oldestTime: 1000, barsLoaded: 1500, reason: 'depth' });
    listeners.get('viewport:changed')?.({ from: 1700, to: 2700 });
    listeners.get('viewport:changed')?.({ from: 1300, to: 2300 });
    vi.advanceTimersByTime(100);
    listeners.get('viewport:changed')?.({ from: 1100, to: 2100 });
    vi.advanceTimersByTime(50);
    expect(chart.setMarket).toHaveBeenCalledTimes(1);
    dispose();
  });

  it('does not extend during replay or after a chart is detached', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);
    listeners.get('history:complete')?.({ oldestTime: 1000, barsLoaded: 1500, reason: 'depth' });
    listeners.get('viewport:changed')?.({ from: 1700, to: 2700 });
    chart.replay.state.active = true;
    listeners.get('viewport:changed')?.({ from: 1100, to: 2100 });
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).not.toHaveBeenCalled();
    chart.replay.state.active = false;
    listeners.get('viewport:changed')?.({ from: 1000, to: 2000 });
    dispose();
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).not.toHaveBeenCalled();
  });

  it('prefetches one more page only after older data arrives near the visible edge', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);
    const emit = (event: string, value: unknown) => listeners.get(event)?.(value);
    emit('history:complete', { oldestTime: 1000, barsLoaded: 1500, reason: 'depth' });
    emit('viewport:changed', { from: 1700, to: 2700 });
    emit('viewport:changed', { from: 1100, to: 2100 });
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).toHaveBeenCalledTimes(1);
    emit('history:complete', { oldestTime: 900, barsLoaded: 3000, reason: 'depth' });
    vi.advanceTimersByTime(150);
    expect(chart.setMarket).toHaveBeenCalledTimes(2);
    expect(chart.setMarket).toHaveBeenLastCalledWith({ bars: 4500 });
    emit('history:complete', { oldestTime: 800, barsLoaded: 4500, reason: 'depth' });
    vi.advanceTimersByTime(500);
    expect(chart.setMarket).toHaveBeenCalledTimes(2);
    dispose();
  });

  it('does not prefetch after the viewport leaves the edge or history is exhausted', () => {
    vi.useFakeTimers();
    const { workspace, chart, listeners } = workspaceHarness();
    const dispose = installVelaPanHistory(workspace);
    const emit = (event: string, value: unknown) => listeners.get(event)?.(value);
    emit('history:complete', { oldestTime: 1000, barsLoaded: 1500, reason: 'depth' });
    emit('viewport:changed', { from: 1700, to: 2700 });
    emit('viewport:changed', { from: 1100, to: 2100 });
    vi.advanceTimersByTime(150);
    emit('viewport:changed', { from: 2000, to: 3000 });
    emit('history:complete', { oldestTime: 900, barsLoaded: 3000, reason: 'depth' });
    vi.advanceTimersByTime(500);
    expect(chart.setMarket).toHaveBeenCalledTimes(1);
    dispose();
  });

});

it('retries the same bounded page if a depth request rejects before committing', async () => {
  vi.useFakeTimers();
  const {workspace,chart,listeners}=workspaceHarness();
  chart.setMarket.mockRejectedValueOnce(new Error('fixture failure'));
  const dispose=installVelaPanHistory(workspace);
  try {
    const emit=(event:string,value:unknown)=>listeners.get(event)?.(value);
    emit('history:complete',{oldestTime:1000,barsLoaded:1500,reason:'depth'});
    emit('viewport:changed',{from:1700,to:2700});
    emit('viewport:changed',{from:1100,to:2100});
    await vi.advanceTimersByTimeAsync(150);
    expect(chart.setMarket).toHaveBeenLastCalledWith({bars:3000});
    await vi.advanceTimersByTimeAsync(5000);
    emit('viewport:changed',{from:900,to:1900});
    await vi.advanceTimersByTimeAsync(150);
    expect(chart.setMarket).toHaveBeenCalledTimes(2);
    expect(chart.setMarket).toHaveBeenLastCalledWith({bars:3000});
  } finally {dispose();}
});
