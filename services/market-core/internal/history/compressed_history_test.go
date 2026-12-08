package history

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func gzipFixture(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	writer := gzip.NewWriter(file)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestCompressedHistoryAndCorrectionOverlay(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	original, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(original) != 375 {
		t.Fatalf("original fixture: %v", err)
	}
	path := store.dayPath(derivedFixtureID, "1m", day)
	gzipFixture(t, path)
	read, err := store.LoadRange(derivedFixtureID, "1m", day, day.AddDate(0, 0, 1))
	if err != nil || len(read) != len(original) {
		t.Fatalf("compressed day: %v", err)
	}
	for i := range original {
		if read[i] != original[i] {
			t.Fatalf("loss of candle metadata at %d", i)
		}
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	rollups, err := reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || len(rollups) != 75 || rollups[0].Volume != 25 {
		t.Fatal("compressed canonical source not reconstructed")
	}
	correction := original[0]
	correction.Revision++
	correction.Volume = 12
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	read, err = store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(read) != len(original) || read[0].Revision != correction.Revision || read[0].Volume != 12 {
		t.Fatal("repair overlay lost canonical history")
	}
	rollups, err = reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || len(rollups) != 75 || rollups[0].Volume != 32 {
		t.Fatal("repair overlay failed to invalidate derived cache")
	}
	if err := store.AppendBar(rollups[0]); err != nil {
		t.Fatal(err)
	}
	gzipFixture(t, store.dayPath(derivedFixtureID, "5m", day))
	persisted, err := reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || len(persisted) != 1 {
		t.Fatal("compressed target file must remain authoritative")
	}
}

func TestCorruptCompressedHistoryFailsClosed(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	path := store.dayPath(derivedFixtureID, "1m", day) + ".gz"
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not gzip"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadDay(derivedFixtureID, "1m", day); err == nil {
		t.Fatal("corrupt compressed file treated as empty history")
	}
}
