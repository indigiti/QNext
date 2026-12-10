package history

import (
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestAPOrderedSuffixAndCorrectionParity(t *testing.T) {
	base := time.Date(2026, 11, 27, 3, 45, 0, 0, time.UTC)
	s := cachedSeries{bars: make(map[string]domain.Bar)}
	s.merge(testBar(base, 100, 0))
	first := s.snapshot()
	s.merge(testBar(base.Add(30*time.Second), 101, 0))
	s.merge(testBar(base.Add(time.Minute), 102, 0))
	if len(s.pending) != 2 {
		t.Fatal("expected ordered append fast path")
	}
	check := func() {
		t.Helper()
		if got, want := s.snapshot(), sortedBars(s.bars); !reflect.DeepEqual(got, want) {
			t.Fatalf("snapshot mismatch: got %+v want %+v", got, want)
		}
	}
	check()
	if len(first) != 1 || first[0].Close != 100 {
		t.Fatal("published snapshot mutated")
	}
	s.merge(testBar(base.Add(30*time.Second), 200, 2))
	s.merge(testBar(base.Add(30*time.Second), 300, 1))
	check()
	s.merge(testBar(base.Add(-30*time.Second), 99, 0))
	check()
	for i := 3; i < 300; i++ {
		s.merge(testBar(base.Add(time.Duration(i)*30*time.Second), float64(i), 0))
	}
	check()
	// Equal-revision replacements remain authoritative, including volume.
	bar := testBar(base, 100, 0)
	bar.Volume = 123
	s.merge(bar)
	check()
}
