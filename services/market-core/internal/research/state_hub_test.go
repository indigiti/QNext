package research

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

type recordingStateConsumer struct {
	updates []ResearchStateUpdate
}

func (c *recordingStateConsumer) ObserveState(update ResearchStateUpdate) error {
	c.updates = append(c.updates, update)
	return nil
}

func TestResearchStateHubNormalizesOnceAndRetainsSpot(t *testing.T) {
	consumer := &recordingStateConsumer{}
	hub := NewResearchStateHub(consumer)
	plan := upstox.ResearchPlan{
		UnderlyingKey: "NSE_INDEX|Nifty 50",
		CurrentExpiry: "2026-10-01",
		Contracts: map[string]upstox.OptionContract{
			"CE": {InstrumentKey: "CE", Expiry: "2026-10-01", StrikePrice: 25000, InstrumentType: "CE"},
		},
	}
	first := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	if err := hub.Observe(upstox.DecodedEnvelope{
		Type:      "live_feed",
		CurrentTS: "1790568000000",
		Feeds: map[string]upstox.Feed{
			"NSE_INDEX|Nifty 50": {LTPC: &upstox.LTPC{LTP: 25010}},
			"CE": {FirstLevelWithGreeks: &upstox.MarketState{
				LTPC: &upstox.LTPC{LTP: 110},
			}},
		},
	}, plan); err != nil {
		t.Fatal(err)
	}
	if len(consumer.updates) != 1 {
		t.Fatalf("updates = %d, want 1", len(consumer.updates))
	}
	update := consumer.updates[0]
	if !update.SpotUpdated || update.Spot != 25010 {
		t.Fatalf("spot = %v updated=%v, want 25010 true", update.Spot, update.SpotUpdated)
	}
	if entry, ok := update.Updates["CE"]; !ok || entry.State.LTPC == nil || entry.State.LTPC.LTP != 110 {
		t.Fatalf("CE update = %+v, want LTP 110", entry)
	}

	spot, state := hub.Snapshot()
	if spot != 25010 || len(state) != 1 {
		t.Fatalf("snapshot spot/state = %v/%d, want 25010/1", spot, len(state))
	}
	if state["CE"].UpdatedAt.IsZero() {
		t.Fatal("cached CE update time is zero")
	}
	_ = first
}

func TestJSONLStoreReusesOpenFileAndPersists(t *testing.T) {
	root := t.TempDir()
	store, err := NewJSONLStore(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("research", "options", "1s", "2026", "09", "2026-09-28.jsonl")
	if err := store.Append(path, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(path, []byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if len(store.files) != 1 {
		t.Fatalf("open files = %d, want 1", len(store.files))
	}
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "one\ntwo\n" {
		t.Fatalf("content = %q, want two durable appends", string(data))
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(path, []byte("three\n")); err == nil {
		t.Fatal("append after close succeeded")
	}
}

func TestOptionRecordingOffPreservesSynPlusJournal(t *testing.T) {
	var baseline []byte
	for _, mode := range []string{"1s+15s", "15s", "off"} {
		for _, parallel := range []bool{false, true} {
			t.Setenv("QNEXT_RESEARCH_OPTION_SNAPSHOT_INTERVALS", mode)
			root := t.TempDir()
			store, err := NewJSONLStore(root)
			if err != nil {
				t.Fatal(err)
			}
			options, err := NewOptionsCollectorWithStore(store)
			if err != nil {
				t.Fatal(err)
			}
			plus, err := NewSynPlusCollectorWithStore(store, SynPlusConfig{
				InstrumentID:           "QNEXT:NIFTY-SYN+",
				Version:                "nifty-syn-plus-v1",
				MinimumValidCandidates: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			hub := NewResearchStateHub(options, plus)
			if parallel {
				hub = NewParallelResearchStateHub(options, plus)
			}
			plan := testPlan()
			plan.NextExpiry = ""
			addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
			at := time.Date(2026, 9, 28, 4, 0, 0, 200_000_000, time.UTC)
			for i := 0; i < 17; i++ {
				if err := hub.Observe(testEnvelope(at.Add(time.Duration(i)*time.Second), 25010, 110, 100), plan); err != nil {
					t.Fatal(err)
				}
			}
			if err := options.Close(); err != nil {
				t.Fatal(err)
			}
			if err := plus.Close(); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(root, "research", "synthetic", "1s", "2026", "09", "2026-09-28.jsonl")
			data, err := os.ReadFile(journal)
			if err != nil || len(data) == 0 {
				t.Fatalf("mode=%s parallel=%t SYN+ journal missing: %v", mode, parallel, err)
			}
			if baseline == nil {
				baseline = data
			} else if string(data) != string(baseline) {
				t.Fatalf("mode=%s parallel=%t changed SYN+ journal", mode, parallel)
			}
			if mode == "off" {
				if len(options.state) != 0 || len(options.buckets) != 0 {
					t.Fatal("disabled recorder retained duplicate state")
				}
				if _, err := os.Stat(filepath.Join(root, "research", "options")); !os.IsNotExist(err) {
					t.Fatalf("disabled recorder wrote option files: %v", err)
				}
			}
		}
	}
}

func TestResearchStateHubSpotOnlyDoesNotAllocateOptionUpdates(t *testing.T) {
	consumer := &recordingStateConsumer{}
	hub := NewResearchStateHub(consumer)
	plan := upstox.ResearchPlan{UnderlyingKey: "spot"}
	if err := hub.Observe(upstox.DecodedEnvelope{
		Type: "live_feed", CurrentTS: "1790568000000",
		Feeds: map[string]upstox.Feed{"spot": {LTPC: &upstox.LTPC{LTP: 25010}}},
	}, plan); err != nil {
		t.Fatal(err)
	}
	if len(consumer.updates) != 1 || !consumer.updates[0].SpotUpdated ||
		consumer.updates[0].Spot != 25010 || consumer.updates[0].Updates != nil {
		t.Fatalf("unexpected spot-only update: %+v", consumer.updates)
	}
}

func TestChartResearchHubPreservesUpdatesWithoutDuplicateState(t *testing.T) {
	regularConsumer, leanConsumer := &recordingStateConsumer{}, &recordingStateConsumer{}
	regular := NewResearchStateHub(regularConsumer)
	lean := NewChartResearchStateHub(leanConsumer)
	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	at := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		frame := testEnvelope(at.Add(time.Duration(i)*time.Second), 25010, 110, 100)
		if err := regular.Observe(frame, plan); err != nil {
			t.Fatal(err)
		}
		if err := lean.Observe(frame, plan); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(regularConsumer.updates, leanConsumer.updates) {
		t.Fatal("chart hub changed normalized input")
	}
	if lean.state != nil {
		t.Fatal("chart hub retained unnecessary rich state")
	}
}
