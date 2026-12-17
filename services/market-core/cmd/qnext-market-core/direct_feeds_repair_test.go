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

func TestDirectRepairRejectsInvalidResponseBeforeWriteAndUpgradesEvidence(t *testing.T) {
	store := history.New(t.TempDir())
	to := time.Now().UTC().Truncate(time.Minute)
	step := 5 * time.Second
	at := to.Add(-step)
	id := "OKX:BTC-USDT-SWAP"
	bar := domain.Bar{InstrumentID: id, Timeframe: "5s", OpenTime: at,
		CloseTime: to, Open: 100, High: 102, Low: 99, Close: 101, Volume: 3,
		Final: true, Quality: domain.QualityRecovered, AuthorityProvider: "okx",
		VolumeSource: "OKX_BTC_CONTRACT_TRADES", VolumeStatus: "OBSERVED"}
	invalid := bar
	invalid.High = 90
	response := []domain.Bar{bar, invalid}
	binding := directfeed.Binding{
		Instrument: symbol.Instrument{ID: id}, Provider: "okx",
		History: func(_ context.Context, _ string, _, _ time.Time) ([]domain.Bar, error) {
			return response, nil
		},
	}
	broker := stream.NewBroker(32, 8)
	repair := func() error {
		return repairDirectLane(context.Background(), binding, store, broker, "5s", at, to)
	}
	if err := repair(); err == nil {
		t.Fatal("invalid response accepted")
	}
	if bars, err := store.LoadRange(id, "5s", at, to); err != nil || len(bars) != 0 {
		t.Fatalf("invalid response wrote history: %+v %v", bars, err)
	}
	prior := bar
	prior.Quality = domain.QualityDegraded
	prior.VolumeSource = ""
	prior.VolumeStatus = ""
	if err := store.AppendBar(prior); err != nil {
		t.Fatal(err)
	}
	response = []domain.Bar{bar}
	for i := 0; i < 2; i++ {
		if err := repair(); err != nil {
			t.Fatal(err)
		}
	}
	bars, err := store.LoadRange(id, "5s", at, to)
	if err != nil || len(bars) != 1 || bars[0].Revision != 1 || bars[0].Quality != domain.QualityRecovered ||
		bars[0].VolumeSource != bar.VolumeSource || bars[0].VolumeStatus != "OBSERVED" {
		t.Fatalf("metadata recovery failed: %+v %v", bars, err)
	}
}

func TestDirectRepairRespectsProviderHistoryCapabilities(t *testing.T) {
	store := history.New(t.TempDir())
	to := time.Now().UTC().Truncate(time.Minute)
	binding := directfeed.Binding{
		Instrument:        symbol.Instrument{ID: "BITUNIX:BTCUSDT"},
		Provider:          "bitunix",
		HistoryTimeframes: []string{"1m"},
		History: func(_ context.Context, tf string, _, _ time.Time) ([]domain.Bar, error) {
			if tf != "1m" {
				t.Fatalf("unsupported repair requested: %s", tf)
			}
			return nil, nil
		},
	}
	if err := repairDirectFeed(context.Background(), binding, store, stream.NewBroker(32, 8), to.Add(-time.Minute), to); err != nil {
		t.Fatal(err)
	}
}

func TestDirectLiveStartupDoesNotWaitForHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	historyStarted := make(chan struct{}, 1)
	liveStarted := make(chan struct{}, 1)
	id := "OKX:XAU-USDT-SWAP"
	binding := directfeed.Binding{
		Instrument: symbol.Instrument{ID: id}, Provider: "okx",
		HistoryTimeframes: []string{"1m"},
		History: func(ctx context.Context, _ string, _, _ time.Time) ([]domain.Bar, error) {
			historyStarted <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		},
		Run: func(ctx context.Context, _ func(domain.Tick) error, _ func(context.Context) error) error {
			liveStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		},
	}
	states := []directFeedState{{Active: true, Spec: directfeed.Spec{InstrumentID: id}, Binding: binding}}
	if err := runDirectFeeds(ctx, states, history.New(t.TempDir()), stream.NewBroker(32, 8), nil); err != nil {
		t.Fatal(err)
	}
	for _, started := range []chan struct{}{historyStarted, liveStarted} {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("live ingestion or history worker did not start independently")
		}
	}
}

func TestDirectRepairOneSecondRecordingIsExplicit(t *testing.T) {
	to := time.Now().UTC().Truncate(time.Minute)
	store := history.New(t.TempDir())
	broker := stream.NewBroker(32, 8)
	var calls []string
	binding := directfeed.Binding{
		Instrument:        symbol.Instrument{ID: "OKX:XAU-USDT-SWAP"},
		Provider:          "okx",
		HistoryTimeframes: []string{"1m", "5s", "1s"},
		History: func(_ context.Context, tf string, from, end time.Time) ([]domain.Bar, error) {
			calls = append(calls, tf)
			if tf == "1s" && end.Sub(from) > 5*time.Minute {
				t.Fatal("unbounded 1s repair")
			}
			return nil, nil
		},
	}
	if err := repairDirectFeed(context.Background(), binding, store, broker, to.Add(-24*time.Hour), to); err != nil || len(calls) != 2 {
		t.Fatalf("default repair unexpectedly enabled 1s: %v %v", calls, err)
	}
	calls = nil
	if err := repairDirectFeed(context.Background(), binding, store, broker, to.Add(-24*time.Hour), to, true); err != nil || len(calls) != 3 || calls[2] != "1s" {
		t.Fatalf("explicit 1s repair missing: %v %v", calls, err)
	}
}
