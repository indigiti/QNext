package stream

import (
	"errors"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/research"
)

func TestCanonicalAutoActivationOnCleanTradingDay(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	root := t.TempDir()
	store := history.New(root)
	at := time.Date(2026, 12, 8, 3, 45, 0, 0, time.UTC)
	broker := NewBroker(64, 8)
	handler := NewWebSocketHandler(broker).(*WebSocketHandler)
	id := "QNEXT:NIFTY-SYN+"
	active, err := handler.ActivateCanonicalSynPlus(root, id, []string{"5s", "15s", "1m"}, store, at, false)
	if err != nil || !active || handler.shadow.canonical == nil {
		t.Fatalf("clean trading day did not activate: %v %v", active, err)
	}
	if err := handler.ObserveLocalSynPlus(research.SynPlusSnapshot{
		Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
		Expiry: "2026-12-08", SnapshotAtMS: at.Add(time.Second).UnixMilli(), Value: 25001, Quality: "GOOD",
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok := broker.LatestBar(id, "5s"); !ok || got.Close != 25001 {
		t.Fatalf("activated pipeline did not publish live price: %+v", got)
	}
}

func TestCanonicalAutoActivationPreservesLegacyOnPreflightConflict(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	for _, strict := range []bool{false, true} {
		root := t.TempDir()
		store := history.New(root)
		at := time.Date(2026, 12, 8, 3, 45, 0, 0, time.UTC)
		id := "QNEXT:NIFTY-SYN+"
		old := domain.Bar{
			InstrumentID: id, Timeframe: "5s", OpenTime: at, CloseTime: at.Add(5 * time.Second),
			Open: 25000, High: 25000, Low: 25000, Close: 25000, Final: true, Revision: 3,
			Quality: domain.QualityGood,
		}
		if err := store.AppendBar(old); err != nil {
			t.Fatal(err)
		}
		broker := NewBroker(64, 8)
		handler := NewWebSocketHandler(broker).(*WebSocketHandler)
		active, err := handler.ActivateCanonicalSynPlus(root, id, []string{"5s", "15s", "1m"}, store, at.Add(10*time.Second), strict)
		if active || (strict && !errors.Is(err, ErrCanonicalRecoveryPreflight)) || (!strict && err != nil) {
			t.Fatalf("incompatible history activation: %v %v", active, err)
		}
		if _, ok := broker.LatestBar(id, "5s"); ok || !handler.shadow.lastPriceAt.IsZero() {
			t.Fatal("preflight conflict leaked replay into live broker")
		}
		bars, err := store.LoadDay(id, "5s", at)
		if err != nil || len(bars) != 1 || bars[0].Revision != 3 || bars[0].Close != 25000 {
			t.Fatalf("preflight modified legacy history: %+v %v", bars, err)
		}
		if !strict {
			if handler.shadow.canonical != nil || handler.shadow.history != nil || handler.shadow.activationBlocker == "" {
				t.Fatal("automatic fallback did not retain legacy authority or explain blocker")
			}
			if err := handler.ObserveLocalSynPlus(research.SynPlusSnapshot{
				Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
				Expiry: "2026-12-08", SnapshotAtMS: at.Add(11 * time.Second).UnixMilli(), Value: 25001, Quality: "GOOD",
			}); err != nil {
				t.Fatal(err)
			}
			if got, ok := broker.LatestBar(id, "15s"); !ok || got.Close != 25001 {
				t.Fatalf("existing chart path unavailable after guarded fallback: %+v", got)
			}
		}
	}
}
