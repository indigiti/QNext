package history

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func omissionFixture(t *testing.T) (*Store, time.Time, []domain.Bar) {
	t.Helper()
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
	store.EnableCanonicalWriteAudit()
	// Unit fixtures bypass only the deployment retention prerequisite.
	store.omission = &canonicalOmission{
		from: day, ids: map[string]bool{derivedFixtureID: true},
		resolve: pipeline.HistoricalSourceTimeframe, reconstruct: pipeline.ReconstructClosedIntraday,
		equal: pipeline.HistoricalBarsEquivalent,
	}
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) != 375 {
		t.Fatalf("canonical source fixture: %d %v", len(source), err)
	}
	bars, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source[370:], candle.New("fixture"))
	if err != nil || incomplete != 0 || len(bars) != 1 {
		t.Fatalf("target fixture: %d %d %v", len(bars), incomplete, err)
	}
	return store, day, bars
}

func TestVerifiedOmissionAllEntryPoints(t *testing.T) {
	for _, mode := range []string{"sync", "batch", "async"} {
		t.Run(mode, func(t *testing.T) {
			store, day, bars := omissionFixture(t)
			switch mode {
			case "sync":
				if err := store.AppendBar(bars[0]); err != nil {
					t.Fatal(err)
				}
			case "batch":
				if err := store.AppendRecoveryBatch(bars); err != nil {
					t.Fatal(err)
				}
			case "async":
				if err := store.AppendBarAsync(bars[0]); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := store.CloseAsync(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if !partitionMissing(store.dayPath(derivedFixtureID, "5m", day)) {
				t.Fatal("proven target was physically written")
			}
			persisted, err := store.LoadDay(derivedFixtureID, "5m", day)
			if err != nil || len(persisted) != 0 {
				t.Fatal("omitted target polluted authoritative cache")
			}
			reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
			if err := reader.EnableIndianPartialTargetsFrom(day, map[string]bool{derivedFixtureID: true}); err != nil {
				t.Fatal(err)
			}
			got, err := reader.LoadRange(derivedFixtureID, "5m", bars[0].OpenTime, bars[0].CloseTime)
			if err != nil || len(got) != 1 || !pipeline.HistoricalBarsEquivalent(bars[0], got[0]) {
				t.Fatalf("omitted target not reconstructable: %+v %v", got, err)
			}
			if store.VerifiedCanonicalOmissionStats().Omitted != 1 || store.CanonicalWriteAudit()["derived_candidate"].Records != 0 {
				t.Fatal("physical write accounting is inaccurate")
			}
		})
	}
}

func TestVerifiedOmissionRetainsCorrectionsAndMismatches(t *testing.T) {
	store, day, bars := omissionFixture(t)
	bar := bars[0]
	bar.Volume++
	if err := store.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	if store.VerifiedCanonicalOmissionStats().Held != 1 {
		t.Fatal("non-identical target not held")
	}
	bar = bars[0]
	bar.Revision = 2
	bar.Corrected = true
	if err := store.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != 1 || got[0].Revision != 2 {
		t.Fatalf("protected correction lost: %+v %v", got, err)
	}
}

func TestVerifiedOmissionRejectsChangedSourcePartition(t *testing.T) {
	store, day, bars := omissionFixture(t)
	path := store.dayPath(derivedFixtureID, "1m", day)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n"); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(bars[0]); err != nil {
		t.Fatal(err)
	}
	if store.VerifiedCanonicalOmissionStats().Omitted != 0 || partitionMissing(store.dayPath(derivedFixtureID, "5m", day)) {
		t.Fatal("externally changed source authorized omission")
	}
}

func TestCanonicalProofIndependentInstrumentProgress(t *testing.T) {
	store, day, _ := omissionFixture(t)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) == 0 {
		t.Fatalf("missing fixture source: %v", err)
	}
	locked := store.omission.proofState(derivedFixtureID)
	var other string
	for _, id := range []string{"NSE:BANKNIFTY", "BSE:SENSEX", "QNEXT:BANKNIFTY-SYN", "NSE:FINNIFTY"} {
		if store.omission.proofState(id) != locked {
			other = id
			break
		}
	}
	if other == "" {
		t.Fatal("fixture requires an independent shard")
	}
	store.omission.ids[other] = true
	bar := source[0]
	bar.InstrumentID = other
	locked.mu.Lock()
	done := make(chan error, 1)
	go func() { done <- store.AppendBar(bar) }()
	select {
	case err := <-done:
		locked.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		locked.mu.Unlock()
		<-done
		t.Fatal("independent instrument waited for unrelated proof lock")
	}
	got, err := store.LoadDay(other, "1m", day)
	if err != nil || len(got) != 1 || got[0].Close != bar.Close {
		t.Fatalf("independent durable write mismatch: %+v %v", got, err)
	}
}
