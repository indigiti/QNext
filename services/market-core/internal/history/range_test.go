package history

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestLoadRangeFiltersCanonicalBars(t *testing.T) {
	store := New(t.TempDir())
	base := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		bar := testBar(base.Add(time.Duration(i)*30*time.Second), 25101+float64(i), 0)
		if err := store.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
	}

	bars, err := store.LoadRange("NSE:NIFTY50", "30s", base.Add(30*time.Second), base.Add(90*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 {
		t.Fatalf("expected 2 bars, got %d", len(bars))
	}
	if bars[0].Close != 25102 || bars[1].Close != 25103 {
		t.Fatalf("unexpected range: %+v", bars)
	}
}

func TestCurrentDayRangeSnapshotRevisionAndIsolation(t *testing.T) {
	store := New(t.TempDir())
	base := time.Now().UTC().Truncate(24 * time.Hour).Add(time.Hour)
	store.cache.now = func() time.Time { return base }
	bar := testBar(base, 25101, 0)
	if err := store.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	read := func() []domain.Bar {
		t.Helper()
		bars, err := store.LoadRange(bar.InstrumentID, bar.Timeframe, base, base.Add(time.Minute))
		if err != nil || len(bars) != 1 {
			t.Fatalf("range: %v, bars=%d", err, len(bars))
		}
		return bars
	}
	first := read()
	first[0].Close = 0
	if next := read(); next[0].Close != 25101 {
		t.Fatal("caller mutated the cache snapshot")
	}
	corrected := testBar(base, 25102, 1)
	if err := store.AppendBar(corrected); err != nil {
		t.Fatal(err)
	}
	if next := read(); next[0].Close != 25102 {
		t.Fatal("cache did not expose the corrected revision")
	}
}
