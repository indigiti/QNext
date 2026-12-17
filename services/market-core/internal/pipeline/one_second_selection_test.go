package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
)

func TestOneSecondSelectionKeepsSharedCanonicalLanes(t *testing.T) {
	store := history.New(t.TempDir())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := store.CloseAsync(ctx); err != nil {
			t.Error(err)
		}
	})
	ids := map[string]bool{"OKX:A": true, "OKX:B": true}
	selection := map[string]bool{"OKX:A": true}
	p, err := NewWithOneSecondSelection(candle.NewWithUTCInstruments("fixture", ids), store, []string{"1s", "5s", "15s", "1m"}, selection)
	if err != nil {
		t.Fatal(err)
	}
	selection["OKX:B"] = true
	start := time.Date(2026, 12, 10, 4, 0, 0, 0, time.UTC)
	for i := 0; i <= 60; i++ {
		for _, id := range []string{"OKX:A", "OKX:B"} {
			at := start.Add(time.Duration(i) * time.Second)
			tick := domain.Tick{InstrumentID: id, Provider: "fixture", EventTime: at, ReceivedTime: at, Price: 100 + float64(i), Quality: domain.QualityGood}
			if _, err := p.ApplyTick(tick); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.AdvanceClock(start.Add(time.Duration(i)*time.Second), nil); err != nil {
			t.Fatal(err)
		}
	}
	// Finalization enqueues asynchronous writes. Read back only after the
	// durability barrier, rather than racing the history writer.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := store.FlushAsync(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"OKX:A", "OKX:B"} {
		for _, tf := range []string{"1s", "5s", "15s", "1m"} {
			bars, err := store.LoadDay(id, tf, start)
			want := map[string]int{"1s": 60, "5s": 12, "15s": 4, "1m": 1}[tf]
			if id == "OKX:B" && tf == "1s" {
				want = 0
			}
			if err != nil || len(bars) != want {
				t.Fatalf("%s %s: got %d want %d: %v", id, tf, len(bars), want, err)
			}
			step := map[string]int{"1s": 1, "5s": 5, "15s": 15, "1m": 60}[tf]
			for i, bar := range bars {
				open := 100 + float64(i*step)
				closePrice := open + float64(step-1)
				if !bar.Final || bar.Open != open || bar.Low != open || bar.Close != closePrice || bar.High != closePrice {
					t.Fatalf("%s %s bucket %d: unexpected OHLC: %+v", id, tf, i, bar)
				}
			}
		}
	}
}
