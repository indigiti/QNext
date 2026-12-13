package upstox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/marketconfig"
)

type fakeHistoricalRangeFetcher struct {
	minutes []ProviderCandle
	weekly  []ProviderCandle
	monthly []ProviderCandle
}

func (f fakeHistoricalRangeFetcher) FetchRange(
	context.Context,
	string,
	string,
	time.Time,
	time.Time,
) ([]ProviderCandle, error) {
	return append([]ProviderCandle(nil), f.minutes...), nil
}

func (f fakeHistoricalRangeFetcher) FetchWeeklyRange(
	context.Context,
	string,
	string,
	time.Time,
	time.Time,
) ([]ProviderCandle, error) {
	return append([]ProviderCandle(nil), f.weekly...), nil
}

func (f fakeHistoricalRangeFetcher) FetchMonthlyRange(
	context.Context,
	string,
	string,
	time.Time,
	time.Time,
) ([]ProviderCandle, error) {
	return append([]ProviderCandle(nil), f.monthly...), nil
}

type repairResyncCollector struct {
	calls []string
}

func (r *repairResyncCollector) PublishResync(instrumentID, timeframe, reason string) {
	r.calls = append(r.calls, instrumentID+"|"+timeframe+"|"+reason)
}

func TestHistoricalRepairBuildsExpandedIntervalsAndIsIdempotent(t *testing.T) {
	ist := time.FixedZone("IST", 5*60*60+30*60)
	sessionStart := time.Date(2026, 9, 24, 9, 15, 0, 0, ist)
	minutes := make([]ProviderCandle, 0, 375)
	for i := 0; i < 375; i++ {
		price := 25000 + float64(i)/10
		minutes = append(minutes, ProviderCandle{
			OpenTime: sessionStart.Add(time.Duration(i) * time.Minute).UTC(),
			Open:     price,
			High:     price + 2,
			Low:      price - 2,
			Close:    price + 1,
			Volume:   float64(i + 1),
		})
	}

	store := history.New(t.TempDir())
	resync := &repairResyncCollector{}
	repairer := &HistoricalRepairer{
		Client:      fakeHistoricalRangeFetcher{minutes: minutes},
		AccessToken: "token",
		History:     store,
		Calendars:   marketcalendar.DefaultRegistry(),
		Markets:     []marketconfig.MarketConfig{marketconfig.DefaultMarkets()[0]},
		Resync:      resync,
		Now: func() time.Time {
			return time.Date(2026, 9, 25, 16, 0, 0, 0, ist).UTC()
		},
	}

	first, err := repairer.Repair(context.Background(), HistoricalRepairRequest{
		Days:   3,
		Reason: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := first.Markets[0].Timeframes
	for _, timeframe := range []string{
		"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
		"1h", "2h", "3h", "4h", "1D",
	} {
		counts, ok := got[timeframe]
		if !ok || counts.Missing == 0 {
			t.Fatalf("%s should be repaired on first run: %+v", timeframe, counts)
		}
	}
	if got["4h"].Missing != 2 {
		t.Fatalf("expected two session-clamped 4h bars, got %+v", got["4h"])
	}

	second, err := repairer.Repair(context.Background(), HistoricalRepairRequest{Days: 3})
	if err != nil {
		t.Fatal(err)
	}
	for _, timeframe := range []string{"1m", "10m", "1h", "4h", "1D"} {
		counts := second.Markets[0].Timeframes[timeframe]
		if counts.Missing != 0 || counts.Corrected != 0 || counts.Unchanged == 0 {
			t.Fatalf("%s should be idempotent on second run: %+v", timeframe, counts)
		}
	}
}

type isolatedFailureFetcher struct {
	fakeHistoricalRangeFetcher
	failingKey string
}

func (f isolatedFailureFetcher) FetchRange(_ context.Context, _ string, key string, _, _ time.Time) ([]ProviderCandle, error) {
	if key == f.failingKey {
		return nil, errors.New("source unavailable")
	}
	return append([]ProviderCandle(nil), f.minutes...), nil
}

func TestHistoricalRepairContinuesAfterMarketSourceFailure(t *testing.T) {
	markets := marketconfig.DefaultMarkets()
	if len(markets) < 2 {
		t.Fatal("expected at least two default markets")
	}
	ist := time.FixedZone("IST", 19800)
	at := time.Date(2026, 9, 24, 9, 15, 0, 0, ist).UTC()
	repairer := &HistoricalRepairer{
		Client: isolatedFailureFetcher{
			fakeHistoricalRangeFetcher: fakeHistoricalRangeFetcher{minutes: []ProviderCandle{
				{OpenTime: at, Open: 100, High: 102, Low: 99, Close: 101},
			}},
			failingKey: markets[0].Underlying.ProviderKey,
		},
		History:    history.New(t.TempDir()),
		Calendars:  marketcalendar.DefaultRegistry(),
		Markets:    markets[:2],
		Timeframes: []string{"1m"},
		Now:        func() time.Time { return at.Add(24 * time.Hour) },
	}
	result, err := repairer.Repair(context.Background(), HistoricalRepairRequest{Days: 3, IntradayOnly: true})
	if err == nil || len(result.Markets) != 2 {
		t.Fatalf("expected partial results and error, got %+v / %v", result, err)
	}
	if result.Markets[1].Timeframes["1m"].Missing != 1 {
		t.Fatalf("healthy market was not repaired: %+v", result.Markets[1])
	}
	status := repairer.Status()
	if status.Running || status.LastError == "" || status.LastResult == nil || len(status.LastResult.Markets) != 2 {
		t.Fatalf("partial failure status lost: %+v", status)
	}
}

func TestDailyRepairRequiresExactSessionCoverage(t *testing.T) {
	def := marketcalendar.NSEEquities2026()
	ist := time.FixedZone("IST", 19800)
	open := time.Date(2026, 9, 24, 9, 15, 0, 0, ist)
	complete := make([]domain.Bar, 375)
	for i := range complete {
		at := open.Add(time.Duration(i) * time.Minute)
		complete[i] = domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "1m", OpenTime: at.UTC(),
			CloseTime: at.Add(time.Minute).UTC(), Open: 100, High: 102, Low: 99, Close: 101, Volume: 1, Final: true}
	}
	now := open.Add(8 * time.Hour)
	if got := aggregateDailyBars(complete, def, now); len(got) != 1 || got[0].Volume != 375 {
		t.Fatalf("valid daily repair: %+v", got)
	}
	for _, kind := range []string{"duplicate", "wrong_close", "mixed_identity", "holiday", "weekend"} {
		bars := append([]domain.Bar(nil), complete...)
		switch kind {
		case "duplicate":
			bars[10] = bars[9]
		case "wrong_close":
			bars[10].CloseTime = bars[10].CloseTime.Add(time.Second)
		case "mixed_identity":
			bars[10].InstrumentID = "BSE:SENSEX"
		case "holiday", "weekend":
			days := 8
			if kind == "weekend" {
				days = 2
			}
			for i := range bars {
				bars[i].OpenTime = bars[i].OpenTime.AddDate(0, 0, days)
				bars[i].CloseTime = bars[i].CloseTime.AddDate(0, 0, days)
			}
		}
		if got := aggregateDailyBars(bars, def, now.AddDate(0, 0, 10)); len(got) != 0 {
			t.Fatalf("%s produced a false daily final", kind)
		}
	}
}

func TestMonthlyRepairRequiresDistinctCanonicalMonths(t *testing.T) {
	ist := time.FixedZone("IST", 19800)
	open := time.Date(2026, 1, 1, 0, 0, 0, 0, ist)
	months := make([]domain.Bar, 3)
	for i := range months {
		at := open.AddDate(0, i, 0)
		months[i] = domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "1M", OpenTime: at.UTC(),
			CloseTime: at.AddDate(0, 1, 0).UTC(), Open: 100, High: 102, Low: 99, Close: 101, Volume: 5, Final: true}
	}
	now := open.AddDate(0, 4, 0)
	if got := aggregateCalendarBars(months, "3M", now); len(got) != 1 || got[0].Volume != 15 {
		t.Fatalf("valid quarter repair: %+v", got)
	}
	for _, kind := range []string{"duplicate", "wrong_timeframe", "wrong_close", "mixed_identity"} {
		bars := append([]domain.Bar(nil), months...)
		switch kind {
		case "duplicate":
			bars[1] = bars[0]
		case "wrong_timeframe":
			bars[1].Timeframe = "1D"
		case "wrong_close":
			bars[1].CloseTime = bars[1].CloseTime.Add(time.Hour)
		case "mixed_identity":
			bars[1].InstrumentID = "BSE:SENSEX"
		}
		if got := aggregateCalendarBars(bars, "3M", now); len(got) != 0 {
			t.Fatalf("%s produced false quarterly final", kind)
		}
	}
}

func TestCalendarRepairRejectsUncertifiedDatesAndPartialWeeks(t *testing.T) {
	def := marketcalendar.NSEEquities2026()
	ist := time.FixedZone("IST", 19800)
	open := time.Date(2027, 1, 4, 9, 15, 0, 0, ist)
	minutes := make([]domain.Bar, 375)
	for i := range minutes {
		at := open.Add(time.Duration(i) * time.Minute)
		minutes[i] = domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "1m", OpenTime: at.UTC(),
			CloseTime: at.Add(time.Minute).UTC(), Open: 100, High: 102, Low: 99, Close: 101, Final: true}
	}
	if got := aggregateDailyBars(minutes, def, open.Add(8*time.Hour)); len(got) != 0 {
		t.Fatal("daily repair escaped certified calendar")
	}
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, ist)
	partial := []domain.Bar{{InstrumentID: "NSE:NIFTY50", Timeframe: "1D", OpenTime: day.UTC(),
		CloseTime: day.AddDate(0, 0, 1).UTC(), Open: 100, High: 102, Low: 99, Close: 101, Final: true}}
	if got := aggregateCalendarBars(partial, "1W", day.AddDate(0, 0, 8)); len(got) != 0 {
		t.Fatal("partial week was falsely finalized")
	}
}
