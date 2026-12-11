package history

import (
	"os"
	"testing"
	"time"
)

func TestClosedRangeCacheRevisionAndIsolation(t *testing.T) {
	s := New(t.TempDir())
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	fixedCurrentDay(s, day.AddDate(0, 0, 2))
	at := day.Add(4 * time.Hour)
	bar := testBar(at, 25101, 0)
	if err := s.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	read := func() float64 {
		t.Helper()
		got, err := s.LoadRange(bar.InstrumentID, bar.Timeframe, at, at.Add(time.Minute))
		if err != nil || len(got) != 1 {
			t.Fatalf("range: %+v %v", got, err)
		}
		value := got[0].Close
		got[0].Close = 0
		return value
	}
	if read() != 25101 || read() != 25101 || s.closed.count != 1 {
		t.Fatal("cache did not preserve immutable range results")
	}
	gzipFixture(t, s.dayPath(bar.InstrumentID, bar.Timeframe, day))
	if read() != 25101 {
		t.Fatal("compression changed range")
	}
	bar.Close, bar.Revision = 25102, 1
	if err := s.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	if read() != 25102 {
		t.Fatal("cache masked correction")
	}
	path := s.dayPath(bar.InstrumentID, bar.Timeframe, day)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("invalid history\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadRange(bar.InstrumentID, bar.Timeframe, at, at.Add(time.Minute)); err == nil {
		t.Fatal("cache masked corrupt overlay")
	}
}

func TestClosedRangeCacheBoundsAndRetiredBypass(t *testing.T) {
	s := New(t.TempDir())
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	fixedCurrentDay(s, day.AddDate(0, 0, 20))
	for i := 0; i < closedRangeMaxEntries+2; i++ {
		at := day.AddDate(0, 0, i).Add(4 * time.Hour)
		bar := testBar(at, 25101, 0)
		if err := s.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadRange(bar.InstrumentID, bar.Timeframe, at, at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.closed.entries) != closedRangeMaxEntries || s.closed.count != closedRangeMaxEntries {
		t.Fatal("cache entry bound violated")
	}
	at := day.AddDate(0, 0, closedRangeMaxEntries+1).Add(4 * time.Hour)
	bar := testBar(at, 25101, 0)
	path := s.dayPath(bar.InstrumentID, bar.Timeframe, at)
	if err := os.WriteFile(path+".ref", []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.closedRangeDay(bar.InstrumentID, bar.Timeframe, at.Truncate(24*time.Hour)); ok {
		t.Fatal("retired reference was served from ordinary cache")
	}
}
