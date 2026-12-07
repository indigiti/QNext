package research

import (
	"reflect"
	"testing"
	"time"
)

func TestSynPlusScratchDoesNotMutatePublishedCandidates(t *testing.T) {
	at := time.Date(2026, 9, 28, 4, 0, 1, 0, time.UTC)
	c := &SynPlusCollector{
		cfg:  SynPlusConfig{MinimumValidCandidates: 1, MaxLegAge: 2 * time.Second, MaxLegTimeSkew: time.Second},
		legs: make(map[string]synPlusLeg),
	}
	plan := testPlan()
	addPair(c, &plan, at, "a", 25000, 110, 100, plan.CurrentExpiry)
	first := c.evaluate(plan, at, at.UnixMilli())
	saved := append([]SynPlusCandidate(nil), first.Candidates...)
	delete(plan.Contracts, "a-CE")
	delete(plan.Contracts, "a-PE")
	addPair(c, &plan, at, "b", 25100, 120, 90, plan.CurrentExpiry)
	second := c.evaluate(plan, at, at.UnixMilli())
	if !reflect.DeepEqual(first.Candidates, saved) {
		t.Fatal("published candidates changed after scratch reuse")
	}
	if second.ValidCandidates != 1 || len(second.Candidates) != 1 || second.Candidates[0].Strike != 25100 {
		t.Fatalf("old strike survived plan change: %+v", second)
	}
}
