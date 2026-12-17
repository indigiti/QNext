package stream

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/research"
)

type canonicalTestHistory struct {
	bars []domain.Bar
}

func (h *canonicalTestHistory) AppendBarAsync(bar domain.Bar) error {
	h.bars = append(h.bars, bar)
	return nil
}

func TestCanonicalSynPlusLiveHistoryAndExpiryParity(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	broker := NewBroker(64, 8)
	handler := NewWebSocketHandler(broker).(*WebSocketHandler)
	history := &canonicalTestHistory{}
	id := "QNEXT:NIFTY-SYN+"
	if err := handler.EnableCanonicalSynPlus(id, []string{"5s", "10s", "15s", "45s", "1m"}, history); err != nil {
		t.Fatal(err)
	}
	bridge := handler.shadow
	end, err := time.Parse(time.RFC3339, "2026-12-08T15:30:00+05:30")
	if err != nil {
		t.Fatal(err)
	}
	for i := 60; i > 0; i-- {
		at := end.Add(-time.Duration(i) * time.Second)
		snapshot := research.SynPlusSnapshot{
			Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
			Expiry: "2026-12-08", SnapshotAtMS: at.UnixMilli(), Value: 25000 + float64(60-i), Quality: "GOOD",
		}
		if err := handler.ObserveLocalSynPlus(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := bridge.finalizeSession(end); err != nil {
		t.Fatal(err)
	}
	for _, tf := range []string{"5s", "10s", "15s", "45s", "1m"} {
		got, ok := broker.LatestBar(id, tf)
		if !ok || !got.Final || !got.CloseTime.Equal(end) || got.Close != 25059 {
			t.Fatalf("%s live final: %+v", tf, got)
		}
		found := false
		for _, bar := range history.bars {
			if bar.Timeframe == tf && bar.OpenTime.Equal(got.OpenTime) {
				found = true
				if bar.Open != got.Open || bar.High != got.High || bar.Low != got.Low || bar.Close != got.Close || bar.Volume != got.Volume || bar.Revision != got.Revision {
					t.Fatalf("%s history differs from live: %+v / %+v", tf, bar, got)
				}
			}
		}
		if !found {
			t.Fatalf("missing history final for %s", tf)
		}
	}
	// A delayed, independently journaled futures delta must revise the
	// same final OHLC in both history and the live broker.
	bridge.observeProxyVolumeTick(domain.Tick{
		InstrumentID: bridge.volumeSourceID, Provider: "upstox-futures-proxy",
		Quantity: 25, EventTime: end.Add(-time.Second),
	})
	corrected, ok := broker.LatestBar(id, "5s")
	if !ok || !corrected.Final || corrected.Volume != 25 || corrected.Close != 25059 || !corrected.Corrected {
		t.Fatalf("late futures delta not applied to final: %+v", corrected)
	}
	foundCorrection := false
	for _, bar := range history.bars {
		if bar.Timeframe == "5s" && bar.OpenTime.Equal(corrected.OpenTime) && bar.Revision == corrected.Revision && bar.Volume == corrected.Volume && bar.Close == corrected.Close {
			foundCorrection = true
		}
	}
	if !foundCorrection {
		t.Fatal("corrected volume not persisted")
	}
	count := len(history.bars)
	if err := bridge.finalizeSession(end.Add(time.Second)); err != nil || len(history.bars) != count {
		t.Fatalf("duplicate finalization: %v", err)
	}
	if err := handler.ObserveLocalSynPlus(research.SynPlusSnapshot{
		Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
		Expiry: "2026-12-08", SnapshotAtMS: end.UnixMilli(), Value: 99999, Quality: "GOOD",
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := broker.LatestBar(id, "5s")
	if got.Close != 25059 || len(history.bars) != count {
		t.Fatal("post-expiry snapshot changed canonical history")
	}
}

func TestOrderedSynPlusClockClosesWithoutCarryAndRejectsLatePrice(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	id := "QNEXT:NIFTY-SYN+"
	broker := NewBroker(64, 8)
	handler := NewWebSocketHandler(broker).(*WebSocketHandler)
	history := &canonicalTestHistory{}
	if err := handler.EnableCanonicalSynPlus(id, []string{"1s", "5s", "1m"}, history); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC)
	snapshot := research.SynPlusSnapshot{Schema: research.SynPlusSnapshotSchema, InstrumentID: id,
		Version: "test", Expiry: "2026-12-08", SnapshotAtMS: at.UnixMilli(), Value: 25000, Quality: "GOOD"}
	if err := handler.ObserveLocalSynPlus(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := handler.AdvanceLocalSynPlusClock(id, at.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(history.bars) != 2 {
		t.Fatalf("expected only observed 1s and 5s finals: %+v", history.bars)
	}
	for _, bar := range history.bars {
		if !bar.Final || bar.CarryForward || bar.Close != 25000 {
			t.Fatalf("invalid clock final: %+v", bar)
		}
	}
	snapshot.Value = 99999
	if err := handler.ObserveLocalSynPlus(snapshot); err == nil {
		t.Fatal("sealed clock prefix accepted late price")
	}
	if err := handler.AdvanceLocalSynPlusClock(id, at.Add(time.Minute)); err != nil || len(history.bars) != 2 {
		t.Fatalf("clock manufactured missing data: %+v %v", history.bars, err)
	}
}
