package research

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParallelBoundaryPreservesDurableResearchRecords(t *testing.T) {
	t.Setenv("QNEXT_RESEARCH_OPTION_SNAPSHOT_INTERVALS", "1s+15s")
	roots := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	at := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	for i, root := range roots {
		options, err := NewOptionsCollector(root)
		if err != nil {
			t.Fatal(err)
		}
		plus, err := NewSynPlusCollector(root, SynPlusConfig{
			InstrumentID: "QNEXT:NIFTY-SYN+", Version: "test", MinimumValidCandidates: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		hub := NewResearchStateHub(options, plus)
		var lane *OptionalResearchLane
		if i == 1 {
			hub = NewParallelResearchStateHub(options, plus)
		} else if i == 2 {
			lane = NewOptionalResearchLane(options)
			hub = NewResearchStateHub(plus, lane)
		}
		for tick := 0; tick <= 16; tick++ {
			when := at.Add(time.Duration(tick) * time.Second)
			if err := hub.Observe(testEnvelope(when, 25000+float64(tick), 110+float64(tick), 100), plan); err != nil {
				t.Fatal(err)
			}
		}
		if lane != nil {
			if err := lane.Close(); err != nil {
				t.Fatal(err)
			}
		} else if err := options.Close(); err != nil {
			t.Fatal(err)
		}
		if err := plus.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, dataset := range []string{"options/1s", "options/15s", "synthetic/1s"} {
		path := filepath.Join("research", dataset, "2026", "09", "2026-09-28.jsonl")
		want, err := os.ReadFile(filepath.Join(roots[0], path))
		if err != nil {
			t.Fatal(err)
		}
		for i, root := range roots[1:] {
			got, err := os.ReadFile(filepath.Join(root, path))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("research lane %d changed durable %s records", i+1, dataset)
			}
		}
	}
}
