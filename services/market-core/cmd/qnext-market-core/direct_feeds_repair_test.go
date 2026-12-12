package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/provider/directfeed"
	"github.com/indigiti/QNext/services/market-core/internal/stream"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

func TestDirectRepairIndependentCanonicalLanes(t *testing.T) {
	store := history.New(t.TempDir())
	to := time.Now().UTC().Truncate(time.Minute)
	at := to.Add(-5 * time.Second)
	id := "OKX:BTC-USDT-SWAP"
	bar := domain.Bar{InstrumentID: id, Timeframe: "5s", OpenTime: at,
		CloseTime: to, Open: 100, High: 102, Low: 99, Close: 101,
		Final: true, Quality: domain.QualityRecovered, AuthorityProvider: "okx"}
	binding := directfeed.Binding{
		Instrument: symbol.Instrument{ID: id}, Provider: "okx",
		History: func(_ context.Context, tf string, _, _ time.Time) ([]domain.Bar, error) {
			if tf == "1m" {
				return nil, errors.New("minute endpoint unavailable")
			}
			return []domain.Bar{bar}, nil
		},
	}
	broker := stream.NewBroker(32, 8)
	for i := 0; i < 2; i++ {
		if err := repairDirectFeed(context.Background(), binding, store, broker, to.Add(-time.Minute), to); err == nil {
			t.Fatal("minute failure was hidden")
		}
	}
	bars, err := store.LoadRange(id, "5s", at, to)
	if err != nil || len(bars) != 1 || bars[0].Revision != 1 || bars[0].Close != 101 {
		t.Fatalf("5s recovery did not survive minute failure: %+v %v", bars, err)
	}
}
