/** Optional extensions must never abort core workspace startup. */
export interface OptionalChartExtension {
  name: string;
  load: () => Promise<() => void>;
}

export async function registerOptionalChartExtensions(
  extensions: readonly OptionalChartExtension[],
  report: (name: string, error: unknown) => void,
): Promise<void> {
  // Load independently, then register in the declared order.
  const loaded = await Promise.allSettled(extensions.map(async extension => extension.load()));
  for (const [index, result] of loaded.entries()) {
    try {
      if (result.status === 'rejected') throw result.reason;
      result.value();
    } catch (error) {
      report(extensions[index]!.name, error);
    }
  }
}
