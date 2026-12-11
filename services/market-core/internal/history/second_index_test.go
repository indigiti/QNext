package history

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestPersistentSecondIndexRestartRevisionAndCorruption(t *testing.T) {
	root := t.TempDir()
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	at := day.Add(4 * time.Hour)
	s := New(root)
	fixedCurrentDay(s, day.AddDate(0, 0, 2))
	s.EnablePersistentSecondIndex(true)
	for i := 0; i < 5; i++ {
		bar := testBar(at.Add(time.Duration(i)*time.Second), float64(100+i), 0)
		bar.Timeframe = "1s"
		bar.CloseTime = bar.OpenTime.Add(time.Second)
		if err := s.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
	}
	bar := testBar(at.Add(time.Second), 200, 1)
	bar.Timeframe = "1s"
	bar.CloseTime = bar.OpenTime.Add(time.Second)
	if err := s.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	from, to := at.Add(time.Second), at.Add(3*time.Second)
	want, err := s.loadDayDiskWindow(bar.InstrumentID, "1s", day, from, to)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadRange(bar.InstrumentID, "1s", from, to)
	if err != nil || !reflect.DeepEqual(got, want) || len(got) != 2 || got[0].Close != 200 {
		t.Fatalf("index parity: %+v %v", got, err)
	}
	slots, err := filepath.Glob(filepath.Join(root, "history-index", "*.json"))
	if err != nil || len(slots) != 1 {
		t.Fatal("persistent index not created", err)
	}
	restart := New(root)
	fixedCurrentDay(restart, day.AddDate(0, 0, 2))
	restart.EnablePersistentSecondIndex(true)
	got, err = restart.LoadRange(bar.InstrumentID, "1s", from, to)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("restart parity", err)
	}
	if err := os.WriteFile(slots[0], []byte("broken cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = restart.LoadRange(bar.InstrumentID, "1s", from, to)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("corrupt cache fallback", err)
	}
	bar.Close, bar.Revision = 201, 2
	if err := restart.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	got, err = restart.LoadRange(bar.InstrumentID, "1s", from, to)
	if err != nil || len(got) != 2 || got[0].Close != 201 {
		t.Fatal("revision invalidation", err)
	}
	path := restart.dayPath(bar.InstrumentID, "1s", day)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("invalid history\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	if _, err := restart.LoadRange(bar.InstrumentID, "1s", from, to); err == nil {
		t.Fatal("index masked invalid source")
	}
}
