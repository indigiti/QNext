package research

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

func TestAPSynPlusTopologyParity(t *testing.T) {
	at := time.Date(2026, 9, 28, 4, 0, 1, 0, time.UTC)
	c := &SynPlusCollector{cfg: SynPlusConfig{MinimumValidCandidates: 1, MaxLegAge: 2 * time.Second, MaxLegTimeSkew: time.Second}, legs: make(map[string]synPlusLeg)}
	plan := testPlan()
	addPair(c, &plan, at, "a", 25000, 110, 95, plan.CurrentExpiry)
	addPair(c, &plan, at, "b", 25050, 85, 120, plan.CurrentExpiry)
	addPair(c, &plan, at, "next", 25000, 500, 1, plan.NextExpiry)
	check := func(when time.Time) {
		t.Helper()
		cold := &SynPlusCollector{cfg: c.cfg, legs: c.legs}
		want := cold.evaluate(plan, when, when.UnixMilli())
		got := c.evaluate(plan, when, when.UnixMilli())
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("cached topology mismatch: got %+v want %+v", got, want)
		}
	}
	check(at)
	check(at)
	if !c.pairReusable || c.pairCount != 4 {
		t.Fatal("expected reusable topology")
	}
	c.legs["a-CE"] = synPlusLeg{state: upstox.MarketState{LTPC: &upstox.LTPC{LTP: 112}}, updatedAt: at}
	check(at)
	check(at.Add(3 * time.Second))
	// Replan in the same map with the same number of contracts.
	delete(plan.Contracts, "b-CE")
	delete(plan.Contracts, "b-PE")
	addPair(c, &plan, at, "c", 25100, 112, 91, plan.CurrentExpiry)
	check(at)
	contract := plan.Contracts["c-CE"]
	contract.StrikePrice = 25200
	plan.Contracts["c-CE"] = contract
	check(at)
	contract.InstrumentType = "unexpected"
	plan.Contracts["c-CE"] = contract
	check(at)
	if c.pairReusable {
		t.Fatal("unknown side must use original rebuild path")
	}
	plan.CurrentExpiry = plan.NextExpiry
	check(at)
}

func TestAPResearchBufferRetention(t *testing.T) {
	var buffer bytes.Buffer
	buffer.WriteString("snapshot")
	releaseResearchBuffer(&buffer)
	if buffer.Len() != 0 || buffer.Cap() == 0 {
		t.Fatal("ordinary capacity should be reusable")
	}
	buffer.Grow(512*1024 + 1)
	releaseResearchBuffer(&buffer)
	if buffer.Len() != 0 || buffer.Cap() != 0 {
		t.Fatal("oversized buffer must be released")
	}
}
