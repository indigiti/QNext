import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { patchVelaRange, resolveVelaRangeChunks, patchVelaGeometry, resolveVelaGeometryChunks } from '../scripts/vela-range-patch';

describe.each(resolveVelaRangeChunks())('pinned Vela actual bundle range adapter (%s)', (chunk) => {
  it('keeps the full generic fallback and sends only changed native lanes with exact dirty bounds', () => {
    const installed = readFileSync(new URL('../node_modules/@luxalgo/vela/dist/' + chunk, import.meta.url), 'utf8');
    const code = patchVelaRange(installed);
    const start = code.indexOf('function modelToValuePatch(model, previous)');
    const end = code.indexOf('function symbolFactsOf', start);
    expect(start).toBeGreaterThan(0);
    expect(end).toBeGreaterThan(start);
    const compile = new Function('isLineLikeSeries', code.slice(start,end) + '\nreturn modelToValuePatch;');
    const patch = compile((s:{kind:string})=>s.kind==='line');
    const key = Symbol.for('qnext.renderer.range.v1');
    const token = {};
    const points = [{time:100,value:1},{time:200,value:2},{time:300,value:3}];
    const previous = {id:'n',paneId:'price',[key]:{token}};
    const current = {id:'n',paneId:'price',series:[
      {id:'a',kind:'line',points},
      {id:'b',kind:'line',points:[{time:100,value:4},{time:200,value:5},{time:300,value:6}]},
    ],fills:[],backgrounds:[],priceLines:[],[key]:{previous:token,from:300,to:300,unchangedSeries:['a']}};
    const fast=patch(current,previous);
    expect(fast.dirty).toEqual({from:300,to:300});
    expect(fast.series.map((s:{seriesId:string})=>s.seriesId)).toEqual(['b']);
    // NativeRenderer replaces an array reference rather than appending a
    // suffix. The complete changed lane is intentionally preserved.
    expect(fast.series[0].points).toBe(current.series[1].points);
    const fallback=patch(current,{...previous,[key]:{token:{}}});
    expect(fallback.dirty).toEqual({from:100,to:300});
    expect(fallback.series).toHaveLength(2);
    expect(patch({...current,anchorTime:100},previous).series).toHaveLength(2);
    expect(()=>patchVelaRange(installed.replace('function modelToValuePatch(model)', 'function incompatible(model)'))).toThrow(/contract changed/);
  });

});

describe.each(resolveVelaGeometryChunks())('pinned Vela GPU upload adapter (%s)', (chunk) => {
  it('reuses allocation and uploads only changed words, with buffer identity and size guards', () => {
    const installed = readFileSync(new URL('../node_modules/@luxalgo/vela/dist/' + chunk, import.meta.url), 'utf8');
    const code = patchVelaGeometry(installed);
    const start = code.indexOf('uploadVbo(gl, view) {');
    const end = code.indexOf('/* qnext-upload-end */', start);
    expect(start).toBeGreaterThan(0);
    expect(end).toBeGreaterThan(start);
    const upload = new Function('return ({' + code.slice(start, end) + '}).uploadVbo;')();
    const calls: Array<{kind:string;offset:number;bytes:number}> = [];
    const gl = {ARRAY_BUFFER:1,DYNAMIC_DRAW:2, bindBuffer(){},
      bufferData(_target:number,view:Float32Array){calls.push({kind:'allocate',offset:0,bytes:view.byteLength});},
      bufferSubData(_target:number,offset:number,view:Float32Array){calls.push({kind:'update',offset,bytes:view.byteLength});}};
    const backend = {vbo:{},vboCapacity:0};
    const vertices = new Float32Array(4096);
    const run = (view=vertices) => upload.call(backend,gl,view);
    run(); run();
    expect(calls).toEqual([{kind:'allocate',offset:0,bytes:16384}]);
    vertices[4090]=3; run();
    expect(calls.at(-1)).toEqual({kind:'update',offset:4090*4,bytes:4});
    vertices[4090]=0; run();
    expect(calls.at(-1)).toEqual({kind:'update',offset:4090*4,bytes:4});
    vertices.fill(4); run();
    expect(calls.at(-1)).toEqual({kind:'update',offset:0,bytes:16384});
    backend.vbo={}; backend.vboCapacity=0; run();
    expect(calls.at(-1)).toEqual({kind:'allocate',offset:0,bytes:16384});
    run(vertices.subarray(0,2000));
    expect(calls.at(-1)).toEqual({kind:'update',offset:0,bytes:8000});
    expect(backend.vboCapacity).toBe(16384);
    expect(calls).toHaveLength(6);
    expect(()=>patchVelaGeometry(installed.replace('uploadVbo(gl, view)', 'incompatible(gl, view)'))).toThrow(/contract changed/);
  });
});
