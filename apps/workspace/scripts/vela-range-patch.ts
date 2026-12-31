import { readFileSync, readdirSync } from 'node:fs';
import type { Plugin } from 'vite';

// This is a deliberately narrow build adapter for the pinned Apache-2.0
// Vela distribution, not an unrestricted runtime monkey-patch. An upstream
// version/contract change must be reviewed before the next build.
export const VELA_RANGE_VERSION = '0.11.7';
// QNeXT imports Vela via its ESM package exports; standalone IIFE/global bundles
// are not part of the Vite module graph and have a different generated format.
const dist = new URL('../node_modules/@luxalgo/vela/dist/', import.meta.url);

// Bundle filenames are content hashes, not a stable upstream API. Locate the
// implementations and require every existing patch contract to match.
export function resolveVelaRangeChunks(): string[] {
  const candidates = readdirSync(dist).filter(name => name.endsWith('.js') && !name.endsWith('.global.js'))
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
  return out;
}

// Vela 0.11.7 centralizes both normal and glow uploads in uploadVbo.
// Match its complete allocation contract, independently of the engine chunk.
const uploadContract = /uploadVbo\(gl, view\)\s*\{\s*gl\.bindBuffer\(gl\.ARRAY_BUFFER, this\.vbo\);\s*const bytes = view\.byteLength;\s*if \(bytes <= this\.vboCapacity && typeof gl\.bufferSubData === ["']function["']\)\s*\{\s*gl\.bufferSubData\(gl\.ARRAY_BUFFER, 0, view\);\s*\}\s*else\s*\{\s*gl\.bufferData\(gl\.ARRAY_BUFFER, view, gl\.DYNAMIC_DRAW\);\s*this\.vboCapacity = bytes;\s*\}\s*\}/g;

export function patchVelaGeometry(source: string): string {
  const matches = [...source.matchAll(uploadContract)];
  if (matches.length !== 1) throw Error('Vela geometry upload contract changed: expected one uploadVbo implementation, found ' + matches.length);
  return source.replace(matches[0][0], `uploadVbo(gl, view) {
    gl.bindBuffer(gl.ARRAY_BUFFER, this.vbo);
    const bytes = view.byteLength;
    const canReuse = bytes <= this.vboCapacity && typeof gl.bufferSubData === "function";
    const tracked = this.vbo && bytes >= 4096 && bytes <= 1048576 && typeof gl.bufferSubData === "function";
    const words = tracked ? new Uint32Array(view.buffer, view.byteOffset, view.length) : null;
    const shadow = this.qnextGeometryShadow;
    if (canReuse && words && shadow && shadow.buffer === this.vbo && shadow.words.length === words.length) {
      const prior = shadow.words;
      let first = 0;
      while (first < words.length && words[first] === prior[first]) first++;
      if (first === words.length) return;
      let end = words.length;
      while (end > first && words[end - 1] === prior[end - 1]) end--;
      if (end - first > words.length / 2) {
        gl.bufferSubData(gl.ARRAY_BUFFER, 0, view);
        prior.set(words);
      } else {
        gl.bufferSubData(gl.ARRAY_BUFFER, first * 4, view.subarray(first, end));
        prior.set(words.subarray(first, end), first);
      }
      return;
    }
    if (canReuse) gl.bufferSubData(gl.ARRAY_BUFFER, 0, view);
    else {
      gl.bufferData(gl.ARRAY_BUFFER, view, gl.DYNAMIC_DRAW);
      this.vboCapacity = bytes;
    }
    this.qnextGeometryShadow = words ? { buffer: this.vbo, words: words.slice() } : null;
  } /* qnext-upload-end */`);
}

export function resolveVelaGeometryChunks(): string[] {
  const candidates = readdirSync(dist).filter(name => name.endsWith('.js') && !name.endsWith('.global.js'))
    .filter(name => readFileSync(new URL(name, dist), 'utf8').includes('uploadVbo(gl, view)'));
  if (!candidates.length) throw Error('Vela geometry upload contract changed: no implementation found');
  for (const name of candidates) {
    try { patchVelaGeometry(readFileSync(new URL(name, dist), 'utf8')); }
    catch (error) { throw Error('Vela geometry upload contract changed in ' + name + ': ' + String(error)); }
  }
  return candidates.sort();
}

export function velaRangePatch(): Plugin {
  let seen = false;
  let geometrySeen = false;
  let geometryChunks: string[] = [];
  let chunks: string[] = [];
  return {
    name: 'qnext-vela-native-range',
    apply: 'build',
    enforce: 'pre',
    buildStart() {
      seen = false;
      geometrySeen = false;
      const manifest = JSON.parse(readFileSync(new URL('../node_modules/@luxalgo/vela/package.json', import.meta.url), 'utf8'));
      if (manifest.version !== VELA_RANGE_VERSION) this.error('Review Vela native range adapter for version ' + manifest.version);
      chunks = resolveVelaRangeChunks();
      geometryChunks = resolveVelaGeometryChunks();
    },
    transform(source, id) {
      const normalized = id.replaceAll('\\', '/');
      const range = chunks.some(chunk => normalized.endsWith('/@luxalgo/vela/dist/' + chunk));
      const geometry = geometryChunks.some(chunk => normalized.endsWith('/@luxalgo/vela/dist/' + chunk));
      if (!range && !geometry) return;
      let code = source;
      if (range) { code = patchVelaRange(code); seen = true; }
      if (geometry) { code = patchVelaGeometry(code); geometrySeen = true; }
      return {code, map: null};
    },
    buildEnd(error) {
      if (!error && (!seen || !geometrySeen)) this.error('Pinned Vela renderer range or geometry adapter was not applied');
    },
  };
}
