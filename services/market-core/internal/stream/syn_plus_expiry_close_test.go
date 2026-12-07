package stream

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/research"
)

func TestSynPlusExpiryFinalizesAt1530WithoutNextTick(t *testing.T) {
	t.Setenv("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:NIFTY-SYN+")
	broker := NewBroker(32, 8)
	bridge := newSynPlusShadowBridge(broker)
	if bridge == nil {
		t.Fatal("missing bridge")
	}
	at, _ := time.Parse(time.RFC3339, "2026-12-08T15:29:59+05:30")
	snapshot := research.SynPlusSnapshot{
		Schema:       research.SynPlusSnapshotSchema,
		InstrumentID: "QNEXT:NIFTY-SYN+",
		Version:      "test",
		Expiry:       "2026-12-08",
		SnapshotAtMS: at.UnixMilli(),
		Value:        25000,
		Quality:      "GOOD",
	}
	if err := bridge.observe(snapshot); err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Second)
	if err := bridge.finalizeSession(end); err != nil {
		t.Fatal(err)
	}
	bar, ok := broker.LatestBar(bridge.instrumentID, "15s")
	if !ok || !bar.Final || !bar.CloseTime.Equal(end) {
		t.Fatalf("missing terminal bar: %+v", bar)
	}
	snapshot.SnapshotAtMS = end.UnixMilli()
	snapshot.Value = 26000
	if err := bridge.observe(snapshot); err != nil {
		t.Fatal(err)
	}
	bar, _ = broker.LatestBar(bridge.instrumentID, "15s")
	if !bar.Final || bar.Close != 25000 {
		t.Fatalf("post-expiry update changed chart: %+v", bar)
	}
}
