import { readFileSync, readdirSync } from 'node:fs';
import type { Plugin } from 'vite';

// This is a deliberately narrow build adapter for the pinned Apache-2.0
// Vela distribution, not an unrestricted runtime monkey-patch. An upstream
// version/contract change must be reviewed before the next build.
export const VELA_RANGE_VERSION = '0.11.7';
const dist = new URL('../node_modules/@luxalgo/vela/dist/', import.meta.url);

// Bundle filenames are content hashes, not a stable upstream API. Locate the
// implementations and require every existing patch contract to match.
export function resolveVelaRangeChunks(): string[] {
  const candidates = readdirSync(dist).filter(name => name.endsWith('.js'))
    .filter(name => readFileSync(new URL(name, dist), 'utf8').includes('function modelToValuePatch(model)'));
  if (!candidates.length) throw Error('Vela range adapter contract changed: no implementation found');
  for (const name of candidates) {
    try { patchVelaRange(readFileSync(new URL(name, dist), 'utf8')); }
    catch (error) { throw Error('Vela range adapter contract changed in ' + name + ': ' + String(error)); }
  }
  return candidates.sort();
}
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
  // The same GL geometry buffer is used by both normal and glow passes.
  // Track its exact last upload, not guessed time or model identity.
  const upload = 'gl.bufferData(gl.ARRAY_BUFFER, b.view, gl.DYNAMIC_DRAW);';
  if (out.split(upload).length !== 3) throw Error('Vela geometry upload contract changed');
  out = out.replaceAll(upload, 'qnextUploadGeometry(gl, this.vbo, b.view);');
  out = replaceOnce(out, 'function modelToValuePatch(model, previous) {', `const qnextGeometryShadow = new WeakMap();
function qnextUploadGeometry(gl, buffer, view) {
  // A single bounded CPU shadow per actual GL buffer; a restored context
  // creates a new buffer identity and automatically takes the full path.
  const size = view.byteLength;
  const words = new Uint32Array(view.buffer, view.byteOffset, view.length);
  if (!buffer || size < 4096 || size > 1048576) {
    if (buffer) qnextGeometryShadow.delete(buffer);
    gl.bufferData(gl.ARRAY_BUFFER, view, gl.DYNAMIC_DRAW);
    return;
  }
  let prior = qnextGeometryShadow.get(buffer);
  if (!prior || prior.length !== words.length) {
    gl.bufferData(gl.ARRAY_BUFFER, view, gl.DYNAMIC_DRAW);
    qnextGeometryShadow.set(buffer, words.slice());
    return;
  }
  let first = 0;
  while (first < words.length && words[first] === prior[first]) first++;
  if (first === words.length) return;
  let end = words.length;
  while (end > first && words[end-1] === prior[end-1]) end--;
  if (end - first > words.length / 2) {
    gl.bufferData(gl.ARRAY_BUFFER, view, gl.DYNAMIC_DRAW);
    prior.set(words);
  } else {
    gl.bufferSubData(gl.ARRAY_BUFFER, first * 4, view.subarray(first, end));
    prior.set(words.subarray(first, end), first);
  }
}
function modelToValuePatch(model, previous) {`);
  return out;
}

export function velaRangePatch(): Plugin {
  let seen = false;
  let chunks: string[] = [];
  return {
    name: 'qnext-vela-native-range',
    apply: 'build',
    enforce: 'pre',
    buildStart() {
      seen = false;
      const manifest = JSON.parse(readFileSync(new URL('../node_modules/@luxalgo/vela/package.json', import.meta.url), 'utf8'));
      if (manifest.version !== VELA_RANGE_VERSION) this.error('Review Vela native range adapter for version ' + manifest.version);
      chunks = resolveVelaRangeChunks();
    },
    transform(source, id) {
      if (!chunks.some(chunk => id.replaceAll('\\', '/').endsWith('/@luxalgo/vela/dist/' + chunk))) return;
      seen = true;
      return {code: patchVelaRange(source), map: null};
    },
    buildEnd(error) {
      if (!error && !seen) this.error('Pinned Vela renderer range adapter was not applied');
    },
  };
}
