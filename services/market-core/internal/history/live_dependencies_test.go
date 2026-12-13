package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func TestLiveDependencyReferenceReadsAfterRestartAndCorrection(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) != 375 {
		t.Fatal("source fixture", err)
	}
	targets, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(targets) != 75 {
		t.Fatal("target fixture", err)
	}
	header, err := json.Marshal(liveDependencyHeader{Schema: liveDependencySchema, Instrument: derivedFixtureID,
		Day: day.Format("2006-01-02"), Source: "1m", Target: "5m"})
	if err != nil {
		t.Fatal(err)
	}
	raw := append(header, '\n')
	for i, target := range targets {
		bucket, err := buildLiveDependency(target, source[i*5:(i+1)*5])
		if err != nil {
			t.Fatal(err)
		}
		line, err := json.Marshal(bucket)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, line...)
		raw = append(raw, '\n')
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".ref", raw, 0640); err != nil {
		t.Fatal(err)
	}
	// Duplicate source retries may have different persistence timestamps.
	retry := source[0]
	retry.CreatedAt = retry.CreatedAt.Add(time.Second)
	if err := store.AppendBar(retry); err != nil {
		t.Fatal(err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 100
	correction.Corrected = true
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	store = New(store.root)
	got, err := store.LoadRange(derivedFixtureID, "5m", day.AddDate(0, 0, -40), day.AddDate(0, 0, 1))
	want := make([]domain.Bar, len(targets))
	for i, target := range targets {
		want[i] = fromBar(target).toBar()
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("original compact history lost after source correction: %v", err)
	}
	target := targets[0]
	target.Revision++
	target.Corrected = true
	target.Volume += 100
	if err := store.AppendBar(target); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != len(targets) || got[0].Revision != 1 || got[0].Volume != target.Volume {
		t.Fatal("physical target correction did not override compact base", err)
	}
	if err := os.WriteFile(path+".ref", raw[:len(raw)-1], 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadDay(derivedFixtureID, "5m", day); err == nil {
		t.Fatal("torn dependency reference silently accepted")
	}
}
