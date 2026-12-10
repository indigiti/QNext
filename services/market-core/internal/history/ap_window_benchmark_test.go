package history

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Identical benchmark fixture for release #195 and AP candidate. It uses
// the existing disk format and LoadRange API, with no warm day-cache path.
func BenchmarkAPHistoricalCompressedWindow(b *testing.B) {
	s := New(b.TempDir())
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	fixedCurrentDay(s, day.AddDate(0, 0, 2))
	at := day.Add(4 * time.Hour)
	id, tf := "NSE:NIFTY50", "5s"
	path := s.dayPath(id, tf, day) + ".gz"
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		b.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	zip := gzip.NewWriter(file)
	encoder := json.NewEncoder(zip)
	for i := 0; i < 4500; i++ {
		bar := testBar(at.Add(time.Duration(i)*5*time.Second), 25100+float64(i%10), 0)
		bar.Timeframe = tf
		bar.CloseTime = bar.OpenTime.Add(5 * time.Second)
		if err := encoder.Encode(fromBar(bar)); err != nil {
			b.Fatal(err)
		}
	}
	if err := zip.Close(); err != nil {
		b.Fatal(err)
	}
	if err := file.Close(); err != nil {
		b.Fatal(err)
	}
	from := at.Add(3 * time.Hour)
	to := from.Add(2 * time.Minute)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bars, err := s.LoadRange(id, tf, from, to)
		if err != nil || len(bars) != 24 || !bars[0].OpenTime.Equal(from) {
			b.Fatal("invalid compressed range", err)
		}
	}
}
