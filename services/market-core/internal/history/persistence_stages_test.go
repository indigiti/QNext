package history

import "testing"

func TestStageTimingSnapshotReportsApproximateTailAndMaximum(t *testing.T) {
	var timing stageTiming
	for _, elapsedUS := range []uint64{0, 1, 2, 3, 4, 100} {
		timing.recordLatency(elapsedUS)
		timing.count.Add(1)
		timing.micros.Add(elapsedUS)
	}

	sample := timing.snapshot()
	if sample.Count != 6 || sample.TotalUS != 110 || sample.MaxUS != 100 {
		t.Fatalf("unexpected counters: %+v", sample)
	}
	if sample.P50US != 3 {
		t.Errorf("p50 estimate = %d, want 3", sample.P50US)
	}
	if sample.P95US != 127 || sample.P99US != 127 {
		t.Errorf("tail estimates = p95 %d, p99 %d; want 127 for the bucket containing 100", sample.P95US, sample.P99US)
	}
}

func TestStageTimingSnapshotIsZeroBeforeSamples(t *testing.T) {
	var timing stageTiming
	sample := timing.snapshot()
	if sample.P50US != 0 || sample.P95US != 0 || sample.P99US != 0 || sample.MaxUS != 0 {
		t.Fatalf("empty timing snapshot is not zero: %+v", sample)
	}
}
