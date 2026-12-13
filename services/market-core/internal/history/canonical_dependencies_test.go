package history

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func TestCanonicalDependencySurvivesRestartAndCorrection(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	targets, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(targets) != 75 {
		t.Fatalf("fixture: %d %d %v", len(targets), incomplete, err)
	}
	if err := store.AppendRecoveryBatch(targets); err != nil {
		t.Fatal(err)
	}
	original, err := store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.BuildCanonicalDependencyDay(derivedFixtureID, "5m", day, pipeline.HistoricalSourceTimeframe,
		pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	var restored CanonicalDependencyDay
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	// Remove only the disposable fixture target to simulate a compact day.
	if err := os.Remove(store.dayPath(derivedFixtureID, "5m", day)); err != nil {
		t.Fatal(err)
	}
	source[0].Revision++
	source[0].Volume += 100
	source[0].Corrected = true
	if err := store.AppendBar(source[0]); err != nil {
		t.Fatal(err)
	}
	store = New(root)
	recovered, err := store.ResolveCanonicalDependencyDay(restored, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if err != nil || !reflect.DeepEqual(original, recovered) {
		t.Fatalf("original history not recovered after correction: %v", err)
	}
	restored.Buckets[0].SourceHash = restored.Buckets[0].TargetHash
	if _, err := store.ResolveCanonicalDependencyDay(restored, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday); err == nil {
		t.Fatal("changed dependency accepted")
	}
	// Compaction that discards old canonical revisions must fail closed.
	path := store.dayPath(derivedFixtureID, "1m", day)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendRecoveryBatch(source[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveCanonicalDependencyDay(proof, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday); err == nil {
		t.Fatal("missing original revision accepted")
	}
}
