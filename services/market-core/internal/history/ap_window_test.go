package history

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestAPHistoricalWindowMatchesFullDay(t *testing.T) {
	s := New(t.TempDir())
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	fixedCurrentDay(s, day.AddDate(0, 0, 2))
	at := day.Add(4 * time.Hour)
	id, tf := "NSE:NIFTY50", "30s"
	var bars []domain.Bar
	for i := 0; i < 120; i++ {
		bars = append(bars, testBar(at.Add(time.Duration(i)*30*time.Second), 25100+float64(i), 0))
	}
	if err := s.appendSameFileBatch(bars); err != nil {
		t.Fatal(err)
	}
	from, to := at.Add(10*time.Minute), at.Add(12*time.Minute)
	check := func() {
		t.Helper()
		all, err := s.LoadDay(id, tf, day)
		if err != nil {
			t.Fatal(err)
		}
		var want []domain.Bar
		for _, bar := range all {
			if !bar.OpenTime.Before(from) && bar.OpenTime.Before(to) {
				want = append(want, bar)
			}
		}
		got, err := s.LoadRange(id, tf, from, to)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("range mismatch: %v %v", got, err)
		}
	}
	check()
	gzipFixture(t, s.dayPath(id, tf, day))
	check()
	corrected := testBar(from, 25250, 2)
	corrected.Volume = 99
	corrected.VolumeSource = "FUTURES_PROXY"
	corrected.VolumeStatus = "OBSERVED"
	stale := testBar(from, 100, 1)
	equalRevision := corrected
	equalRevision.Volume = 123
	if err := s.appendSameFileBatch([]domain.Bar{corrected, stale, equalRevision}); err != nil {
		t.Fatal(err)
	}
	check()
	got, err := s.LoadRange(id, tf, from, to)
	if err != nil || len(got) != 4 || got[0].Volume != 123 || got[0].Revision != 2 {
		t.Fatalf("revision parity: %v %v", got, err)
	}
	// A malformed row outside the requested time range must still fail.
	file, err := os.OpenFile(s.dayPath(id, tf, day), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("{\"schema\":\"INVALID\",\"open_time_ms\":1}\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadRange(id, tf, from, to); err == nil {
		t.Fatal("out-of-window corruption was ignored")
	}
}

func TestAPRetiredPartialWindowPreservesVerifiedArchive(t *testing.T) {
	s, day, _, _, original := retiredFixture(t)
	fixedCurrentDay(s, day.AddDate(0, 0, 2))
	got, err := s.LoadRange(derivedFixtureID, "5m", original[2].OpenTime, original[5].OpenTime)
	if err != nil || !reflect.DeepEqual(got, original[2:5]) {
		t.Fatalf("retired range mismatch: %v %v", got, err)
	}
}
