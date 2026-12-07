package integrity

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestDedupeSinkDropsRepeatedLTPCSnapshot(t *testing.T) {
	var delivered []domain.Tick
	sink := NewDedupeSink(8, func(tick domain.Tick) error {
		delivered = append(delivered, tick)
		return nil
	})

	tick := domain.Tick{
		Provider:     "upstox",
		InstrumentID: "NSE:NIFTY50",
		Price:        25100,
		EventTime:    time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC),
	}
	if err := sink.Handle(tick); err != nil {
		t.Fatal(err)
	}
	if err := sink.Handle(tick); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 1 {
		t.Fatalf("expected one delivered tick, got %d", len(delivered))
	}

	tick.Price = 25101
	if err := sink.Handle(tick); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 2 {
		t.Fatalf("price change must remain observable, got %d ticks", len(delivered))
	}

	tick.Quantity = 25
	if err := sink.Handle(tick); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 3 {
		t.Fatalf("quantity change at same price/time must remain observable, got %d ticks", len(delivered))
	}
}

func TestDedupeRingRetainsExactFIFOAcrossWraps(t *testing.T) {
	var delivered int
	sink := NewDedupeSink(4, func(domain.Tick) error {
		delivered++
		return nil
	})
	tick := domain.Tick{
		Provider: "test", InstrumentID: "NSE:NIFTY50",
		EventTime: time.Unix(1700000000, 0),
	}
	for i := 0; i < 1000; i++ {
		tick.Price = float64(i + 1)
		if err := sink.Handle(tick); err != nil {
			t.Fatal(err)
		}
		if err := sink.Handle(tick); err != nil {
			t.Fatal(err)
		}
	}
	if delivered != 1000 || len(sink.seen) != 4 || len(sink.order) != 4 || cap(sink.order) != 4 {
		t.Fatalf("unexpected ring state delivered=%d seen=%d length=%d capacity=%d", delivered, len(sink.seen), len(sink.order), cap(sink.order))
	}
	tick.Price = 997
	if err := sink.Handle(tick); err != nil || delivered != 1000 {
		t.Fatalf("retained fingerprint was not deduplicated: %v", err)
	}
	tick.Price = 996
	if err := sink.Handle(tick); err != nil || delivered != 1001 {
		t.Fatalf("evicted fingerprint must remain observable: %v", err)
	}
}
