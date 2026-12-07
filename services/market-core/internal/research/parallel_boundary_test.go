package research

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParallelBoundaryPreservesDurableResearchRecords(t *testing.T) {
	roots := []string{t.TempDir(), t.TempDir()}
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
		if i == 1 {
			hub = NewParallelResearchStateHub(options, plus)
		}
		for tick := 0; tick <= 16; tick++ {
			when := at.Add(time.Duration(tick) * time.Second)
			if err := hub.Observe(testEnvelope(when, 25000+float64(tick), 110+float64(tick), 100), plan); err != nil {
				t.Fatal(err)
			}
		}
		if err := options.Close(); err != nil {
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
		got, err := os.ReadFile(filepath.Join(roots[1], path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("parallel boundary changed durable %s records", dataset)
		}
	}
}
