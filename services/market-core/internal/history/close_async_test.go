package history

import (
	"context"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestStoreCloseAsyncDrainsOnlyItsWriter(t *testing.T) {
	first := New(t.TempDir())
	second := New(t.TempDir())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, store := range []*Store{first, second} {
			if err := store.CloseAsync(ctx); err != nil {
				t.Errorf("close history writer: %v", err)
			}
		}
	})
	at := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	bar := domain.Bar{
		InstrumentID: "NSE:NIFTY50",
		Timeframe:    "5s",
		OpenTime:     at,
		CloseTime:    at.Add(5 * time.Second),
		Open:         25000,
		High:         25000,
		Low:          25000,
		Close:        25000,
		Final:        true,
	}
	if err := first.AppendBarAsync(bar); err != nil {
		t.Fatal(err)
	}
	if err := second.AppendBarAsync(bar); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := first.CloseAsync(ctx); err != nil {
		t.Fatal(err)
	}
	bars, err := first.LoadDay(bar.InstrumentID, bar.Timeframe, at)
	if err != nil || len(bars) != 1 || !bars[0].Final {
		t.Fatalf("close did not preserve queued final: %+v, %v", bars, err)
	}
	if err := first.AppendBarAsync(bar); err == nil {
		t.Fatal("closed writer accepted another bar")
	}
	bar.OpenTime = bar.CloseTime
	bar.CloseTime = bar.OpenTime.Add(5 * time.Second)
	if err := second.AppendBarAsync(bar); err != nil {
		t.Fatalf("closing first store affected second: %v", err)
	}
	if err := second.CloseAsync(ctx); err != nil {
		t.Fatal(err)
	}
	bars, err = second.LoadDay(bar.InstrumentID, bar.Timeframe, at)
	if err != nil || len(bars) != 2 {
		t.Fatalf("second store did not preserve both finals: %+v, %v", bars, err)
	}
}
