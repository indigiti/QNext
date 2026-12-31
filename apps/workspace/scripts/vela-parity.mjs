import { Vela } from '@luxalgo/vela';
import { readFileSync } from 'node:fs';

const manifest = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));
const lock = JSON.parse(readFileSync(new URL('../package-lock.json', import.meta.url), 'utf8'));
const expected = {
  '@luxalgo/vela': '0.11.7',
  '@luxalgo/vela-pinets': '0.3.8',
  pinets: '0.13.2',
  'lightweight-charts': '5.3.0',
};
import { VelaWorkspace } from '@luxalgo/vela/workspace';
import { PineEngine, PineWorkerEngine } from '@luxalgo/vela-pinets';
import { registerIcon, registerWidgetAction } from '@luxalgo/vela/plugin';
import { createChart, CandlestickSeries } from 'lightweight-charts';

const shellCSS = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8');

const checks = [
  ['chart dropdown positioner stacks above Vela chart grid',
    /#app \.vela-workspace > \.vela-ui-layer\s*\{\s*z-index:\s*100\s*;/.test(shellCSS)],

  ...Object.entries(expected).map(([name, version]) => [
    `pinned ${name}@${version}`,
    manifest.dependencies?.[name] === version && lock.packages?.['node_modules/' + name]?.version === version,
  ]),
  ['Vela constructor', typeof Vela === 'function'],
  ['in-place setMarket for bounded history and tab resume', typeof Vela.prototype.setMarket === 'function'],
  ['visible-range restoration for pan history', typeof Vela.prototype.getVisibleRange === 'function'],
  ['Vela chart suspend/resume API', typeof Vela.prototype.suspend === 'function' && typeof Vela.prototype.resume === 'function'],
  ['Vela workspace suspend/resume API', typeof VelaWorkspace.prototype.suspend === 'function' && typeof VelaWorkspace.prototype.resume === 'function'],
  ['VelaWorkspace constructor', typeof VelaWorkspace === 'function'],
  ['workspace getState', typeof VelaWorkspace.prototype.getState === 'function'],
  ['workspace applyState', typeof VelaWorkspace.prototype.applyState === 'function'],
  ['workspace destroy', typeof VelaWorkspace.prototype.destroy === 'function'],
  ['Vela fullscreen API (v0.11.7)', typeof VelaWorkspace.prototype.setFullscreen === 'function'],
  ['PineEngine constructor', typeof PineEngine === 'function'],
  ['PineWorkerEngine constructor', typeof PineWorkerEngine === 'function'],
  ['PineEngine streaming capability', new PineEngine().capabilities.streaming === true],
  ['PineWorkerEngine streaming capability', new PineWorkerEngine().capabilities.streaming === true],
  ['Vela icon action API', typeof registerIcon === 'function' && typeof registerWidgetAction === 'function'],
  // v5 exports CandlestickSeries as a series-definition object, not a
  // callable constructor. The chart factory is callable; the series
  // descriptor must exist for chart.addSeries(CandlestickSeries).
  ['Lightweight Charts v5 chart/series API',
    typeof createChart === 'function'
    && CandlestickSeries !== null
    && typeof CandlestickSeries === 'object'],
];

const failed = checks.filter(([, ok]) => !ok);
if (failed.length > 0) {
  for (const [name] of failed) {
    console.error(`VELA_PARITY_FAIL: ${name}`);
  }
  process.exit(1);
}

console.log(`VELA_RUNTIME_PARITY_PASS @luxalgo/vela@${expected['@luxalgo/vela']} + @luxalgo/vela-pinets@${expected['@luxalgo/vela-pinets']}`);
