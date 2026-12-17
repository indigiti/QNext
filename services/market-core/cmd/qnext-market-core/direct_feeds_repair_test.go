package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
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

func TestDirectDiscoveryDoesNotSerializeIndependentMarkets(t *testing.T) {
	reg := directfeed.NewRegistry()
	second := make(chan struct{})
	if err := reg.Register("fixture", func(ctx context.Context, spec directfeed.Spec) (directfeed.Binding, error) {
		if spec.InstrumentID == "TEST:A" {
			select {
			case <-second:
			case <-ctx.Done():
				return directfeed.Binding{}, ctx.Err()
			}
		} else {
			close(second)
		}
		return directfeed.Binding{
			Instrument: symbol.Instrument{ID: spec.InstrumentID, Symbol: spec.InstrumentID, Name: spec.InstrumentID,
				AssetClass: "FUTURES", Exchange: "TEST", Currency: "USD", Timezone: "UTC",
				CalendarID: "OKX_CRYPTO_24_7", DataMode: "stream", Visible: true},
			Provider: "fixture", Key: "shared-key",
			HistoryTimeframes: []string{"1m"},
			History:           func(context.Context, string, time.Time, time.Time) ([]domain.Bar, error) { return nil, nil },
			Run:               func(context.Context, func(domain.Tick) error, func(context.Context) error) error { return nil },
		}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	symbols := symbol.NewRegistry()
	states := prepareDirectFeeds(ctx, reg, symbols, marketcalendar.DefaultRegistry(), []directfeed.Spec{
		{Adapter: "fixture", InstrumentID: "TEST:A", Enabled: true, Record1s: true},
		{Adapter: "fixture", InstrumentID: "TEST:B", Enabled: true},
	})
	if !states[0].Active || states[1].Active || states[1].Error == "" || len(symbols.ListVisible()) != 1 {
		t.Fatalf("discovery or deterministic collision failed: %+v", states)
	}
	frames := states[0].CanonicalRecordingTimeframes
	if len(frames) != 3 || frames[0] != "1s" || frames[1] != "5s" || frames[2] != "1m" ||
		len(states[0].HistoryTimeframes) != 1 || states[0].HistoryTimeframes[0] != "1m" ||
		len(states[1].CanonicalRecordingTimeframes) != 0 {
		t.Fatalf("recording plan confused with REST repair or unavailable binding: %+v", states)
	}
}

func TestDirectSupervisorRestartsOnlyFailedBinding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	runs, repairs := 0, 0
	binding := directfeed.Binding{
		Instrument: symbol.Instrument{ID: "TEST:A"},
		Run: func(context.Context, func(domain.Tick) error, func(context.Context) error) error {
			runs++
			if runs == 2 {
				cancel()
			}
			return errors.New("fixture disconnected")
		},
	}
	superviseDirectFeed(ctx, binding, nil, func(context.Context) error {
		repairs++
		return nil
	}, time.Millisecond)
	if runs != 2 || repairs != 1 {
		t.Fatalf("unexpected restart count: %d / %d", runs, repairs)
	}
}
