package synthetic

import (
	"math/rand"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// Compare the incremental state against rebuilding candidates and the basket
// clock on every input, including clock regressions and ties.
func TestAPIncrementalAssemblerReplayParity(t *testing.T) {
	def := Definition{ID: "SYN", Version: "ap", MinimumValidCandidates: 2, MaxLegAge: 2 * time.Second, MaxLegTimeSkew: time.Second}
	legs := []LegBinding{
		{"C1", 100, LegCall}, {"P1", 100, LegPut},
		{"C2", 110, LegCall}, {"P2", 110, LegPut},
		{"C3", 120, LegCall}, {"P3", 120, LegPut},
	}
	var seq, expectedSeq uint64
	a, err := NewAssembler(def, legs, func() uint64 { seq++; return seq })
	if err != nil {
		t.Fatal(err)
	}
	base := time.Unix(1700000000, 0).UTC()
	latest := make(map[string]domain.Tick)
	rng := rand.New(rand.NewSource(195))
	for i := 0; i < 1000; i++ {
		leg := legs[rng.Intn(len(legs))]
		at := base.Add(time.Duration(rng.Intn(9)) * 500 * time.Millisecond)
		if i < len(legs) {
			leg = legs[i]
			at = base
		}
		// Explicitly overwrite the unique maximum, then tied maxima.
		switch i {
		case 6, 8:
			leg, at = legs[0], base.Add(10*time.Second)
		case 9:
			leg, at = legs[1], base.Add(10*time.Second)
		case 7, 10:
			leg, at = legs[0], base
		case 11:
			leg, at = legs[1], base
		}
		tick := domain.Tick{InstrumentID: leg.InstrumentID, Price: float64(1 + rng.Intn(30)), Quantity: 25, EventTime: at, ReceivedTime: at, ProcessedTime: at, Quality: domain.QualityGood}
		latest[leg.InstrumentID] = tick
		clock := at.UTC()
		for _, v := range latest {
			if v.EventTime.After(clock) {
				clock = v.EventTime.UTC()
			}
		}
		var candidates []Candidate
		for j := 0; j < len(legs); j += 2 {
			call, put := latest[legs[j].InstrumentID], latest[legs[j+1].InstrumentID]
			candidates = append(candidates, Candidate{Strike: legs[j].Strike, CallPrice: call.Price, PutPrice: put.Price, CallEventTime: call.EventTime, PutEventTime: put.EventTime})
		}
		want, err := Compute(def, clock, candidates)
		if err != nil {
			t.Fatal(err)
		}
		got, emitted, err := a.Apply(tick)
		if err != nil || emitted != (want.Quality == domain.QualityGood) {
			t.Fatalf("step %d: emitted=%v want quality=%v err=%v", i, emitted, want.Quality, err)
		}
		if !a.at.Equal(clock) {
			t.Fatalf("step %d: clock=%v want=%v", i, a.at, clock)
		}
		if emitted {
			expectedSeq++
			if got.Price != want.Value || !got.EventTime.Equal(want.EventTime) || got.Quality != want.Quality || got.Sequence != expectedSeq || got.Quantity != tick.Quantity || got.InstrumentID != def.ID || got.Provider != SyntheticProvider || got.SyntheticVersion != def.Version || !got.ReceivedTime.Equal(tick.ReceivedTime) || !got.ProcessedTime.Equal(tick.ProcessedTime) {
				t.Fatalf("step %d: got %+v want %+v", i, got, want)
			}
		}
	}
	before := a.at
	if _, emitted, err := a.Apply(domain.Tick{InstrumentID: "unrelated"}); emitted || err != nil || !a.at.Equal(before) {
		t.Fatal("unrelated tick changed state")
	}
	if _, emitted, err := a.Apply(domain.Tick{InstrumentID: legs[0].InstrumentID}); emitted || err == nil || !a.at.Equal(before) {
		t.Fatal("invalid tick changed state")
	}
}
