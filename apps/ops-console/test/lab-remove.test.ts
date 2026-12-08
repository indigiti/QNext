import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';

const panel = readFileSync(new URL('../src/intelligence-lab-panel.mts', import.meta.url), 'utf8');

describe('Intelligence Lab card removal contract', () => {
  it('uses the selected card ID and verifies the preview response', () => {
    expect(panel).toContain("button.closest<HTMLElement>('.qil-card')?.dataset.experiment");
    expect(panel).toContain("result?.experiment_id === selected.experimentId");
    expect(panel).toContain("op?.request_id === removalRequest.id");
    expect(panel).toContain("preview?.experimentId !== experimentId");
    expect(panel).toContain("previewToken: preview?.token");
  });

  it('protects active and locked experiments and reports reversible quarantine', () => {
    expect(panel).toContain("experiment.removable === true");
    expect(panel).toContain("confirm ? '/intelligence-lab/remove' : '/intelligence-lab/cleanup'");
    expect(panel).not.toContain("canRemove && actionsEnabled");
    expect(panel).toContain("confirm: 'REMOVE UNUSED LAB EXPERIMENT'");
    expect(panel).toContain("Restore batch:");
    expect(panel).toContain("No disk space reclaimed.");
    expect(panel).not.toContain("operation: 'purge'");
  });
});
