import { registerIcon, registerWidgetAction } from '@luxalgo/vela/plugin';
import type { IndicatorModel, ScriptingEngine } from '@luxalgo/vela/plugin';

export const PRICE_LABEL_STORAGE_KEY = 'qnext-vela-overlay-price-labels-v1';
type PreferenceStorage = Pick<Storage, 'getItem' | 'setItem'>;
function browserStorage(): PreferenceStorage | undefined {
  try { return typeof window === 'undefined' ? undefined : window.localStorage; }
  catch { return undefined; }
}
export function readIndicatorPriceLabels(storage = browserStorage()): boolean {
  try { return storage?.getItem(PRICE_LABEL_STORAGE_KEY) === 'on'; }
  catch { return false; }
}
export function saveIndicatorPriceLabels(enabled: boolean, storage = browserStorage()): boolean {
  try {
    if (!storage) return false;
    storage.setItem(PRICE_LABEL_STORAGE_KEY, enabled ? 'on' : 'off');
    return true;
  } catch { return false; }
}

/** Normalize every overlay snapshot before it reaches Vela, including initial
 * models and recomputations. Separate panes and explicit horizontal price
 * lines are unaffected. Opt-in restores the script's own display policy.
 * Copy metadata only; preserve non-enumerable dirty-range tokens and lazy
 * model getters rather than spreading the model or copying geometry.
 */
export function applyIndicatorPriceLabels(model: IndicatorModel, enabled: boolean): IndicatorModel {
  if (enabled || !(model.overlay || model.paneHint === 'price')) return model;
  if (model.series.every(lane => lane.display?.priceScale === false)) return model;
  const series = model.series.map(lane => lane.display?.priceScale === false ? lane : ({
    ...lane, display: { ...lane.display, priceScale: false },
  }));
  return Object.create(Object.getPrototypeOf(model), {
    ...Object.getOwnPropertyDescriptors(model),
    series: { value: series, enumerable: true, configurable: true, writable: true },
  }) as IndicatorModel;
}

export function withIndicatorPriceLabels(engine: ScriptingEngine, enabled: boolean): ScriptingEngine {
  if (enabled) return engine;
  return {
    language: engine.language,
    capabilities: engine.capabilities,
    prepare: (source, id) => engine.prepare(source, id),
    execute: (request, handlers) => engine.execute(request, {
      ...handlers,
      onModel: model => handlers.onModel(applyIndicatorPriceLabels(model, false)),
    }),
  };
}

let registered = false;
/** Apply a fixed policy for the workspace lifetime: no automatic reload,
 * mid-session structural change, cached model replay or script restart. */
export function registerIndicatorPriceLabelAction(active: boolean): void {
  if (registered) return;
  registered = true;
  let next = active;
  registerIcon('qnext-price-labels',
    '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4v16h16M8 8h6M8 12h9M8 16h6"/><path d="M17 6h3v4h-3zM19 14h2v4h-2z"/></svg>');
  registerWidgetAction({
    id: 'qnext.price-labels.toggle', target: 'topbar',
    label: 'Indicator price labels (reload to apply)',
    icon: 'qnext-price-labels', iconOnly: true, align: 'right', mobile: 'menu',
    run: context => {
      if (!saveIndicatorPriceLabels(!next)) {
        context.toast('Indicator label preference could not be saved', 'info');
        return;
      }
      next = !next;
      context.toast(next === active ? 'Indicator price labels unchanged'
        : 'Indicator price labels ' + (next ? 'ON' : 'OFF') + ' — reload chart to apply', 'info');
    },
  });
}
