package research

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/history"
)

func TestTickFlowDurableOrderedIntrasecondPricesAndFreshClock(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 9, 28, 4, 0, 0, 200000000, time.UTC)
	id := "QNEXT:NIFTY-SYN+"
	var published []SynPlusSnapshot
	var cutoff time.Time
	collector, err := NewSynPlusCollector(root, SynPlusConfig{
		InstrumentID:           id,
		Version:                "fixture",
		MinimumValidCandidates: 1,
		ChartTimeframes:        []string{"1s", "5s", "1m"},
		TickFlow:               true,
		OnClockChecked: func(at time.Time) error {
			cutoff = at
			return nil
		},
		OnSnapshotChecked: func(snapshot SynPlusSnapshot) error {
			published = append(published, snapshot)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	hub := NewResearchStateHub(collector)
	for _, call := range []float64{110, 120, 105} {
		if err := hub.Observe(testEnvelope(at, 25010, call, 100), plan); err != nil {
			t.Fatal(err)
		}
	}
	if len(published) != 0 {
		t.Fatal("published before durable group commit")
	}
	if err := hub.AdvanceResearchClock(at.Add(25*time.Millisecond), false); err != nil {
		t.Fatal(err)
	}
	if len(published) != 3 || published[0].Value != 25010 || published[1].Value != 25020 || published[2].Value != 25005 || published[2].TickOrdinal != 3 {
		t.Fatalf("lost intrasecond price or order: %+v", published)
	}
	if err := hub.AdvanceResearchClock(at.Add(1500*time.Millisecond), true); err != nil {
		t.Fatal(err)
	}
	if len(published) != 4 || published[3].Value != 25005 || published[3].SnapshotAtMS != at.Truncate(time.Second).Add(time.Second).UnixMilli() {
		t.Fatalf("fresh quiet second missing: %+v", published)
	}
	if err := hub.AdvanceResearchClock(at.Add(5*time.Second), true); err != nil {
		t.Fatal(err)
	}
	if len(published) != 4 {
		t.Fatal("fabricated stale price")
	}
	if !cutoff.Equal(at.Truncate(time.Second).Add(4 * time.Second)) {
		t.Fatalf("stale clock did not seal elapsed prefix: %v", cutoff)
	}
	status := collector.TickFlowStatus()
	if status["rejected_observations"] != uint64(1) || status["sealed_through_ms"] != cutoff.UnixMilli() || status["last_evaluated_ms"] != cutoff.UnixMilli() {
		t.Fatalf("missing gap evidence: %+v", status)
	}
	for _, snapshot := range published {
		if len(snapshot.Candidates) != 0 || snapshot.ValidCandidates != 1 {
			t.Fatalf("compact tick lost quality counts or retained diagnostics: %+v", snapshot)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := history.FlushAsyncWriters(ctx); err != nil {
		t.Fatal(err)
	}
	bars, err := history.New(root).LoadDay(id, "1s", at)
	if err != nil || len(bars) != 1 || bars[0].Open != 25010 || bars[0].High != 25020 || bars[0].Low != 25005 || bars[0].Close != 25005 {
		t.Fatalf("intrasecond OHLC lost: %+v %v", bars, err)
	}
	replayed, err := ReadSynPlusDay(root, id, at.Add(6*time.Second))
	if err != nil || len(replayed) != len(published) {
		t.Fatalf("journal replay: %d %v", len(replayed), err)
	}
	for i := range replayed {
		if replayed[i].Value != published[i].Value || replayed[i].TickOrdinal != published[i].TickOrdinal {
			t.Fatal("live/recovery order mismatch")
		}
	}
	// A delayed frame cannot rewrite the already committed event-time prefix.
	if err := hub.Observe(testEnvelope(at, 25010, 999, 100), plan); err != nil {
		t.Fatal(err)
	}
	if collector.TickFlowStatus()["late_frames"] != uint64(1) {
		t.Fatal("late frame not reported")
	}
}

func TestTickFlowResetCommitsAcceptedPrefix(t *testing.T) {
	root := t.TempDir()
	collector, err := NewSynPlusCollector(root, SynPlusConfig{
		InstrumentID:           "QNEXT:NIFTY-SYN+",
		Version:                "fixture",
		MinimumValidCandidates: 1,
		TickFlow:               true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	at := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	hub := NewResearchStateHub(collector)
	if err := hub.Observe(testEnvelope(at, 25010, 110, 100), plan); err != nil {
		t.Fatal(err)
	}
	collector.ResetLiveState()
	if err := collector.AdvanceResearchClock(at.Add(time.Second), true); err != nil {
		t.Fatal(err)
	}
	if collector.TickFlowStatus()["pending"] != 0 {
		t.Fatal("reset retained uncommitted data")
	}
	bars, err := ReadSynPlusDay(root, "QNEXT:NIFTY-SYN+", at.Add(time.Second))
	if err != nil || len(bars) != 1 || bars[0].Value != 25010 {
		t.Fatalf("accepted prefix lost at reset: %+v %v", bars, err)
	}
}

func TestTickFlowPublicationFailureRequestsReplayRestart(t *testing.T) {
	collector, err := NewSynPlusCollector(t.TempDir(), SynPlusConfig{
		InstrumentID:           "QNEXT:NIFTY-SYN+",
		Version:                "fixture",
		MinimumValidCandidates: 1,
		TickFlow:               true,
		OnSnapshotChecked: func(SynPlusSnapshot) error {
			return errors.New("fixture publication failure")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	at := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	hub := NewResearchStateHub(collector)
	if err := hub.Observe(testEnvelope(at, 25010, 110, 100), plan); err != nil {
		t.Fatal(err)
	}
	err = hub.AdvanceResearchClock(at.Add(25*time.Millisecond), false)
	if !errors.Is(err, ErrTickFlowRecoveryRequired) || !errors.Is(err, ErrTickFlowRestartRequired) {
		t.Fatalf("publication failure did not request replay restart: %v", err)
	}
	collector.ResetLiveState()
	if err := hub.AdvanceResearchClock(at.Add(time.Second), false); !errors.Is(err, ErrTickFlowRestartRequired) {
		t.Fatalf("reset unexpectedly cleared durable failure: %v", err)
	}
}

func TestCompactTickJournalPreservesAllSnapshotFields(t *testing.T) {
	for _, counts := range [][2]int{{0, 0}, {2, 0}, {0, 3}, {2, 3}} {
		want := SynPlusSnapshot{
			Schema: SynPlusSnapshotSchema, InstrumentID: "QNEXT:NIFTY-SYN+",
			Version: "fixture", SnapshotAtMS: 1798084314685, TickOrdinal: 2,
			SourceCurrentTSMS: 1798084314685, Expiry: "2026-12-29",
			ATM: 25400, Spot: 25424.75, Value: 25444.42220779221,
			BasisToSpot: 19.67220779220952, Quality: "GOOD", ValidCandidates: 34,
			RejectedCandidates: 7, MicropriceLegs: 68, MidLegs: counts[0],
			LTPLegs: counts[1], MedianAbsoluteDeviation: 0.6643538445714512,
		}
		full, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		compact, err := json.Marshal(compactTickJournalRecord{SynPlusSnapshot: want, MidLegs: want.MidLegs, LTPLegs: want.LTPLegs})
		if err != nil {
			t.Fatal(err)
		}
		var got SynPlusSnapshot
		if err := json.Unmarshal(compact, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("journal round trip changed snapshot: %+v %v", got, err)
		}
		if len(compact) > len(full) || (counts == [2]int{} && len(compact) >= len(full)) {
			t.Fatalf("journal did not compact: %d vs %d", len(compact), len(full))
		}
	}
}

func TestTickFlowResetsOvernightSpotWithoutClosingFrame(t *testing.T) {
	collector, err := NewSynPlusCollector(t.TempDir(), SynPlusConfig{
		InstrumentID:           "QNEXT:NIFTY-SYN+",
		Version:                "fixture",
		MinimumValidCandidates: 1,
		TickFlow:               true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	at := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	collector.spot = 99999
	collector.lastSource = at.UnixMilli()
	collector.tickPlan = plan
	next := at.AddDate(0, 0, 1)
	if err := collector.ObserveState(ResearchStateUpdate{
		Plan: plan, SourceTime: next, SourceMS: next.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if collector.spot != 0 || collector.lastSource != 0 {
		t.Fatal("previous trading day's spot or freshness leaked into opening state")
	}
}
