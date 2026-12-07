package synthetic

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestLiveComputeMatchesDiagnosticCompute(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	def := Definition{ID: "test", Version: "v1", MinimumValidCandidates: 2, MaxLegAge: time.Second, MaxLegTimeSkew: time.Second}
	candidates := []Candidate{
		{Strike: 100, CallPrice: 10, PutPrice: 5, CallEventTime: at, PutEventTime: at},
		{Strike: 110, CallPrice: 5, PutPrice: 12, CallEventTime: at, PutEventTime: at},
		{Strike: 120, CallPrice: 1, PutPrice: 30, CallEventTime: at.Add(-2 * time.Second), PutEventTime: at},
	}
	scratch := make([]float64, 0, len(candidates))
	for i := 0; i < 10; i++ {
		candidates[0].CallPrice += float64(i)
		want, err := Compute(def, at, candidates)
		if err != nil {
			t.Fatal(err)
		}
		got, err := compute(def, at, candidates, scratch, false)
		if err != nil || got.Value != want.Value || got.Quality != want.Quality || !got.EventTime.Equal(want.EventTime) || len(got.Candidates) != 0 {
			t.Fatalf("live path diverged: got %+v want %+v err=%v", got, want, err)
		}
	}
	got, err := compute(def, at.Add(2*time.Second), candidates, scratch, false)
	if err != nil || got.Quality != domain.QualityDegraded {
		t.Fatalf("live path must reject stale legs: %+v %v", got, err)
	}
}
