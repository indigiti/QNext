import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { patchVelaRange, resolveVelaRangeChunks } from '../scripts/vela-range-patch';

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

it('uploads only changed geometry words to the actual pinned GL buffer adapter', () => {
  const code=patchVelaRange(readFileSync(new URL('../node_modules/@luxalgo/vela/dist/'+chunk,import.meta.url),'utf8'));
  const start=code.indexOf('const qnextGeometryShadow = new WeakMap();');
  const end=code.indexOf('function modelToValuePatch(model, previous)',start);
  expect(start).toBeGreaterThan(0);
  const upload=new Function(code.slice(start,end)+'\nreturn qnextUploadGeometry;')();
  const calls: Array<{offset:number;bytes:number}>=[];
  const gl={ARRAY_BUFFER:1,DYNAMIC_DRAW:2,
    bufferData(_target:number,view:Float32Array){calls.push({offset:0,bytes:view.byteLength});},
    bufferSubData(_target:number,offset:number,view:Float32Array){calls.push({offset,bytes:view.byteLength});}};
  const buffer={}, nextBuffer={};
  const vertices=new Float32Array(4096);
  upload(gl,buffer,vertices);
  upload(gl,buffer,vertices);
  expect(calls).toEqual([{offset:0,bytes:16384}]);
  vertices[4090]=3;
  upload(gl,buffer,vertices);
  expect(calls.at(-1)).toEqual({offset:4090*4,bytes:4});
  vertices[4090]=0;
  upload(gl,buffer,vertices);
  expect(calls.at(-1)).toEqual({offset:4090*4,bytes:4});
  vertices.fill(4);
  upload(gl,buffer,vertices);
  expect(calls.at(-1)).toEqual({offset:0,bytes:16384});
  upload(gl,nextBuffer,vertices);
  expect(calls.at(-1)).toEqual({offset:0,bytes:16384});
  upload(gl,nextBuffer,vertices.subarray(0,2000));
  expect(calls.at(-1)).toEqual({offset:0,bytes:8000});
  expect(calls).toHaveLength(6);
});

});
