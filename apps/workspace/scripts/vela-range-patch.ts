import { readFileSync } from 'node:fs';
import type { Plugin } from 'vite';

// This is a deliberately narrow build adapter for the pinned Apache-2.0
// Vela distribution, not an unrestricted runtime monkey-patch. An upstream
// version/contract change must be reviewed before the next build.
export const VELA_RANGE_VERSION = '0.11.2';
export const VELA_RANGE_CHUNK = 'chunk-AOOH4S6Z.js';
function replaceOnce(source: string, from: string, to: string): string {
  if (source.split(from).length !== 2) throw Error('Vela range adapter contract changed: ' + from);
  return source.replace(from, to);
}

export function patchVelaRange(source: string): string {
  let out = replaceOnce(source,
    'this.renderer.updateIndicator(record.renderHandle, modelToValuePatch(model));',
    'this.renderer.updateIndicator(record.renderHandle, modelToValuePatch(model, prevModel));');
  out = replaceOnce(out, 'function modelToValuePatch(model) {\n  const series = [];\n  let from = Number.POSITIVE_INFINITY;\n  let to = 0;',
    `function modelToValuePatch(model, previous) {
  const series = [];
  const key = Symbol.for("qnext.renderer.range.v1");
  const candidate = model[key];
  const prior = previous?.[key];
  const hint = candidate && prior && candidate.previous === prior.token &&
    model.paneId === previous.paneId && model.anchorTime === previous.anchorTime ? candidate : null;
  let from = hint ? hint.from : Number.POSITIVE_INFINITY;
  let to = hint ? hint.to : 0;`);
  out = replaceOnce(out, 'for (const s of model.series) {\n    if (s.kind === "candle" || s.kind === "bar") {\n      series.push({ seriesId: s.id, kind: "bars", bars: s.bars, barColors: s.barColors ?? [] });',
    'for (const s of model.series) {\n    if (hint && hint.unchangedSeries.includes(s.id)) continue;\n    if (s.kind === "candle" || s.kind === "bar") {\n      series.push({ seriesId: s.id, kind: "bars", bars: s.bars, barColors: s.barColors ?? [] });');
  out = replaceOnce(out, 'for (const b of s.bars) {\n        if (!b) continue;\n        if (b.time < from) from = b.time;\n        if (b.time > to) to = b.time;\n      }',
    'if (!hint) for (const b of s.bars) {\n        if (!b) continue;\n        if (b.time < from) from = b.time;\n        if (b.time > to) to = b.time;\n      }');
  out = replaceOnce(out, 'for (const p of s.points) {\n        if (!p) continue;\n        if (p.time < from) from = p.time;\n        if (p.time > to) to = p.time;\n      }',
    'if (!hint) for (const p of s.points) {\n        if (!p) continue;\n        if (p.time < from) from = p.time;\n        if (p.time > to) to = p.time;\n      }');
  return out;
}

export function velaRangePatch(): Plugin {
  let seen = false;
  return {
    name: 'qnext-vela-native-range',
    apply: 'build',
    enforce: 'pre',
    buildStart() {
      seen = false;
      const manifest = JSON.parse(readFileSync(new URL('../node_modules/@luxalgo/vela/package.json', import.meta.url), 'utf8'));
      if (manifest.version !== VELA_RANGE_VERSION) this.error('Review Vela native range adapter for version ' + manifest.version);
    },
    transform(source, id) {
      if (!id.replaceAll('\\\\', '/').endsWith('/@luxalgo/vela/dist/' + VELA_RANGE_CHUNK)) return;
      seen = true;
      return {code: patchVelaRange(source), map: null};
    },
    buildEnd(error) {
      if (!error && !seen) this.error('Pinned Vela renderer range adapter was not applied');
    },
  };
}
