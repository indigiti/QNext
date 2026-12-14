import {expect,it} from 'vitest';
import {candleTimeframeRows,renderCandleTimeframeControls} from '../src/candle-timeframes';
import {readFileSync} from 'node:fs';

it('renders the canonical 5s interval exactly once with protected state',()=>{
  const rows=candleTimeframeRows(['5s','1m','5s','15s','1s','15s'],['15s'],['5s','1m'],['15s']);
  expect(rows.core.map(r=>r.timeframe)).toEqual(['1s','5s','1m']);
  expect(rows.core[1]).toEqual({timeframe:'5s',checked:true,locked:true,detail:'CANONICAL / LOCKED'});
  expect(rows.core[2]).toMatchObject({checked:true,locked:true});
  expect(rows.advanced).toEqual([{timeframe:'15s',checked:true,locked:false,detail:'ENABLED / DEFAULT'}]);
  expect(rows.internal5s).toBe(false);
});

it('uses a read-only internal 5s fallback without inventing a writable interval',()=>{
  const rows=candleTimeframeRows(['1m','15s'],['15s'],['1m'],[]);
  expect(rows.internal5s).toBe(true);
  expect(rows.core.map(r=>r.timeframe)).toEqual(['1m']);
  const grid={dataset:{},innerHTML:'',querySelectorAll:()=>[]} as unknown as HTMLElement;
  renderCandleTimeframeControls(grid,['1m','<script>'],[],['1m'],[]);
  expect(grid.innerHTML).toContain('INTERNAL / LOCKED');
  expect(grid.innerHTML).not.toContain('value="5s"');
  expect(grid.innerHTML).not.toContain('<script>');
  expect(grid.innerHTML).toContain('&lt;script&gt;');
  const telemetry=readFileSync(new URL('../src/canonical-5s-admin.ts',import.meta.url),'utf8');
  expect(telemetry).not.toContain('data-canonical-five-second');
  expect(telemetry).not.toContain('grid.prepend(');
});
