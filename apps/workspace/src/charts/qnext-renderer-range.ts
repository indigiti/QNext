import type { IndicatorModel } from '@luxalgo/vela/plugin';

/** Non-enumerable metadata understood only by the pinned Vela build adapter.
 * A unique per-delivery token avoids retaining previous models or histories.
 * Complete immutable arrays still cross the public port. */
export const QNEXT_RENDER_RANGE = Symbol.for('qnext.renderer.range.v1');
type RangeHint = {
  token: object;
  previous?: object;
  from: number;
  to: number;
  unchangedSeries: string[];
};
export function tagNativeRenderRange(model: IndicatorModel, previous: object | undefined,
  from: number, to: number, unchangedSeries: string[]): object {
  const token = {};
  if (Number.isFinite(from) && Number.isFinite(to) && from <= to) {
    Object.defineProperty(model, QNEXT_RENDER_RANGE, {
      value: {token, previous, from, to, unchangedSeries} satisfies RangeHint,
    });
  }
  return token;
}
