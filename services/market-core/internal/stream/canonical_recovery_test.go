package stream

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/research"
	"github.com/indigiti/QNext/services/market-core/internal/volumeledger"
)

func TestCanonicalSynPlusRestartRestoresOHLCAndVolume(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	root := t.TempDir()
	store := history.New(root)
	journal, err := research.NewJSONLStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	at := time.Date(2026, 12, 8, 3, 45, 0, 0, time.UTC)
	id := "QNEXT:NIFTY-SYN+"
	for i := 0; i < 8; i++ {
		snapshot := research.SynPlusSnapshot{
			Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
			Expiry: "2026-12-08", SnapshotAtMS: at.Add(time.Duration(i) * time.Second).UnixMilli(),
			Value: 25000 + float64(i), Quality: "GOOD",
		}
		payload, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if err := journal.Append("research/synthetic/1s/2026/12/2026-12-08.jsonl", append(payload, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	broker := NewBroker(64, 8)
	handler := NewWebSocketHandler(broker).(*WebSocketHandler)
	if err := handler.EnableCanonicalSynPlus(id, []string{"5s", "10s", "15s", "45s", "1m"}, store); err != nil {
		t.Fatal(err)
	}
	sourceID := handler.shadow.volumeSourceID
	ledger := volumeledger.New(root)
	for i := 0; i < 8; i++ {
		when := at.Add(time.Duration(i) * time.Second)
		source := domain.Tick{InstrumentID: "futures", Provider: "upstox", EventTime: when, Sequence: uint64(i + 1), CumulativeVolume: float64(i+1) * 5}
		routed := domain.Tick{InstrumentID: sourceID, Provider: "upstox-futures-proxy", EventTime: when, Quantity: 5}
		if err := ledger.Record(source, routed); err != nil {
			t.Fatal(err)
		}
	}
	if err := handler.RecoverCanonicalSynPlus(root, id, store, at.Add(8*time.Second)); err != nil {
		t.Fatal(err)
	}
	bars, err := store.LoadDay(id, "5s", at)
	if err != nil || len(bars) != 1 || bars[0].Open != 25000 || bars[0].Close != 25004 || bars[0].Volume != 25 || !bars[0].Recovered {
		t.Fatalf("recovered durable final: %+v %v", bars, err)
	}
	forming, ok := broker.LatestBar(id, "5s")
	if !ok || forming.Final || forming.Open != 25005 || forming.Close != 25007 || forming.Volume != 15 {
		t.Fatalf("restored forming state: %+v", forming)
	}
	for _, tf := range []string{"10s", "15s", "45s"} {
		forming, ok := broker.LatestBar(id, tf)
		if !ok || forming.Final || forming.Open != 25000 || forming.Close != 25007 || forming.Volume != 40 {
			t.Fatalf("%s recovered forming state: %+v", tf, forming)
		}
	}
	handler.shadow.observeProxyVolumeTick(domain.Tick{InstrumentID: sourceID, Provider: "upstox-futures-proxy", EventTime: at.Add(8 * time.Second), Quantity: 7})
	if err := handler.ObserveLocalSynPlus(research.SynPlusSnapshot{
		Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
		Expiry: "2026-12-08", SnapshotAtMS: at.Add(8 * time.Second).UnixMilli(), Value: 25008, Quality: "GOOD",
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := broker.LatestBar(id, "5s")
	if got.Open != 25005 || got.Close != 25008 || got.Volume != 22 {
		t.Fatalf("live continuation changed recovered state: %+v", got)
	}
}

func TestRecoveryLaneOrderCanonicalSourcesFirst(t *testing.T) {
	if recoveryLaneOrder("1s") >= recoveryLaneOrder("5s") ||
		recoveryLaneOrder("5s") >= recoveryLaneOrder("1m") {
		t.Fatal("canonical source order changed")
	}
	for _, tf := range []string{"10s", "15s", "45s", "2m", "1h", "1D"} {
		if recoveryLaneOrder(tf) <= recoveryLaneOrder("1m") {
			t.Fatalf("dependent lane %s restored before its canonical source", tf)
		}
	}
}

func TestCanonicalSynPlusRestartFifteenSecondFinal(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	root := t.TempDir()
	store := history.New(root)
	journal, err := research.NewJSONLStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	at := time.Date(2026, 12, 8, 3, 45, 0, 0, time.UTC)
	id := "QNEXT:NIFTY-SYN+"
	broker := NewBroker(64, 8)
	handler := NewWebSocketHandler(broker).(*WebSocketHandler)
	frames := []string{"5s", "15s", "1m"}
	if err := handler.EnableCanonicalSynPlus(id, frames, store); err != nil {
		t.Fatal(err)
	}
	ledger := volumeledger.New(root)
	for i := 0; i < 18; i++ {
		when := at.Add(time.Duration(i) * time.Second)
		payload, err := json.Marshal(research.SynPlusSnapshot{
			Schema: research.SynPlusSnapshotSchema, InstrumentID: id, Version: "test",
			Expiry: "2026-12-08", SnapshotAtMS: when.UnixMilli(),
			Value: 25000 + float64(i), Quality: "GOOD",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := journal.Append("research/synthetic/1s/2026/12/2026-12-08.jsonl", append(payload, '\n')); err != nil {
			t.Fatal(err)
		}
		source := domain.Tick{InstrumentID: "futures", Provider: "upstox", EventTime: when, Sequence: uint64(i + 1), CumulativeVolume: float64(i+1) * 5}
		routed := domain.Tick{InstrumentID: handler.shadow.volumeSourceID, Provider: "upstox-futures-proxy", EventTime: when, Quantity: 5}
		if err := ledger.Record(source, routed); err != nil {
			t.Fatal(err)
		}
	}
	if err := handler.RecoverCanonicalSynPlus(root, id, store, at.Add(18*time.Second)); err != nil {
		t.Fatal(err)
	}
	five, err := store.LoadDay(id, "5s", at)
	if err != nil || len(five) != 3 {
		t.Fatalf("expected three durable 5s children: %+v %v", five, err)
	}
	fifteen, err := store.LoadDay(id, "15s", at)
	if err != nil || len(fifteen) != 1 {
		t.Fatalf("expected one durable 15s final: %+v %v", fifteen, err)
	}
	bar := fifteen[0]
	if !bar.Final || !bar.OpenTime.Equal(at) || bar.Open != five[0].Open ||
		bar.Close != five[2].Close || bar.High != 25014 || bar.Low != 25000 ||
		bar.Volume != five[0].Volume+five[1].Volume+five[2].Volume || bar.Volume != 75 {
		t.Fatalf("15s recovery does not match canonical 5s children: %+v %+v", bar, five)
	}
	forming, ok := broker.LatestBar(id, "15s")
	if !ok || forming.Final || !forming.OpenTime.Equal(at.Add(15*time.Second)) ||
		forming.Open != 25015 || forming.Close != 25017 || forming.Volume != 15 {
		t.Fatalf("15s forming state incorrect after restart: %+v", forming)
	}
}

func TestCanonicalSynPlusRecoveryRejectsOverflowBeforePublication(t *testing.T) {
	t.Setenv("QNEXT_MARKET_CONFIG", "")
	t.Setenv("QNEXT_SYN_PLUS_ENABLED_MARKETS", "NIFTY")
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	root := t.TempDir()
	store := history.New(root)
	at := time.Date(2026, 12, 8, 3, 45, 0, 0, time.UTC)
	id := "QNEXT:NIFTY-SYN+"
	broker := NewBroker(64, 8)
	handler := NewWebSocketHandler(broker).(*WebSocketHandler)
	if err := handler.EnableCanonicalSynPlus(id, []string{"5s", "15s", "1m"}, store); err != nil {
		t.Fatal(err)
	}
	ledger := volumeledger.New(root)
	for i := 0; i < 2; i++ {
		when := at.Add(time.Duration(i) * time.Second)
		source := domain.Tick{InstrumentID: "futures", Provider: "upstox", EventTime: when, Sequence: uint64(i + 1), CumulativeVolume: math.MaxFloat64}
		routed := domain.Tick{InstrumentID: handler.shadow.volumeSourceID, Provider: "upstox-futures-proxy", EventTime: when, Quantity: math.MaxFloat64}
		if err := ledger.Record(source, routed); err != nil {
			t.Fatal(err)
		}
	}
	err := handler.RecoverCanonicalSynPlus(root, id, store, at.Add(3*time.Second))
	if !errors.Is(err, ErrCanonicalRecoveryPreflight) || err.Error() != "SYN+ canonical recovery preflight failed: futures volume recovery total is not finite" {
		t.Fatalf("expected volume overflow preflight blocker, got %v", err)
	}
	if _, ok := broker.LatestBar(id, "5s"); ok || !handler.shadow.recoveryAt.IsZero() {
		t.Fatal("invalid volume recovery published active state")
	}
}
