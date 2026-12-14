import {storageEscape} from './storage-presentation';

export type CandleTimeframeRow = {timeframe: string; locked: boolean; checked: boolean; detail: string};
export function candleTimeframeRows(available: readonly string[], enabled: readonly string[],
  protectedTimeframes: readonly string[], defaults: readonly string[]) {
  const unique = [...new Set(available)];
  const core = ['1s','5s','1m'];
  const selected = new Set(enabled), locked = new Set(protectedTimeframes), standard = new Set(defaults);
  const row = (timeframe: string): CandleTimeframeRow => {
    const protectedInterval = locked.has(timeframe);
    const checked = selected.has(timeframe) || protectedInterval;
    return {timeframe, locked: protectedInterval, checked,
      detail: protectedInterval ? timeframe === '5s' ? 'CANONICAL / LOCKED' : 'CORE / PROTECTED' :
        checked ? standard.has(timeframe) ? 'ENABLED / DEFAULT' : 'ENABLED' : 'DISABLED'};
  };
  return {
    core: core.filter(tf=>unique.includes(tf)).map(row),
    advanced: unique.filter(tf=>!core.includes(tf)).map(row),
    internal5s: !unique.includes('5s'),
  };
}

export function renderCandleTimeframeControls(grid: HTMLElement, available: string[], enabled: string[],
  protectedTimeframes: string[], defaults: string[]): void {
  const rows = candleTimeframeRows(available, enabled, protectedTimeframes, defaults);
  grid.dataset.defaults = JSON.stringify(defaults);
  const markup = (row: CandleTimeframeRow) => {
    const timeframe = storageEscape(row.timeframe);
    return `<label class="market-toggle"><input type="checkbox" name="candle-timeframe" value="${timeframe}"
      ${row.checked ? 'checked' : ''} ${row.locked ? 'disabled data-protected="true"' : ''}/>
      <span><strong>${timeframe}</strong><small>${row.detail}</small></span></label>`;
  };
  const internal = rows.internal5s ? '<div class="market-toggle"><span><strong>5s</strong><small>INTERNAL / LOCKED</small></span></div>' : '';
  grid.innerHTML = '<div class="market-toggle-grid">' + rows.core.map(markup).join('') + internal + '</div>' +
    (rows.advanced.length ? '<details><summary>Advanced candle formation (' + rows.advanced.length +
      ' intervals)</summary><div class="market-toggle-grid">' + rows.advanced.map(markup).join('') + '</div></details>' : '');
  grid.querySelectorAll<HTMLInputElement>('input[name="candle-timeframe"]').forEach(input => {
    input.addEventListener('change', () => {
      const small = input.closest<HTMLLabelElement>('.market-toggle')?.querySelector('small');
      if (small) small.textContent = input.checked ? 'ENABLED' : 'DISABLED';
    });
  });
}
