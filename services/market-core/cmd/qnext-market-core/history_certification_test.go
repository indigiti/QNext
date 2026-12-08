package main

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func TestHistoryCertificationRequiresWholeSourceSession(t *testing.T) {
	const id = "NSE:NIFTY50"
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	open, end := candle.InstrumentSessionBounds(id, day.Add(10*time.Hour))
	for _, count := range []int{5, int(end.Sub(open) / time.Minute)} {
		store := history.New(t.TempDir())
		var source []domain.Bar
		for i := 0; i < count; i++ {
			at := open.Add(time.Duration(i) * time.Minute)
			bar := domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at,
				CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
				Volume: 10, VolumeSource: "FUTURES_PROXY", VolumeStatus: "OBSERVED", Final: true,
				Quality: domain.QualityGood, AuthorityProvider: "fixture", SourceSequence: uint64(i + 1),
				CreatedAt: at.Add(time.Minute)}
			source = append(source, bar)
			if err := store.AppendBar(bar); err != nil {
				t.Fatal(err)
			}
		}
		bars, incomplete, err := pipeline.ReconstructClosedIntraday(id, "5m", source, candle.New("fixture"))
		if err != nil || incomplete != 0 {
			t.Fatal("invalid fixture", err)
		}
		for _, bar := range bars {
			if err := store.AppendBar(bar); err != nil {
				t.Fatal(err)
			}
		}
		result, err := certifyHistoryDay(store, id, "5m", day)
		if err != nil || !result.Parity.Parity {
			t.Fatal("observed fixture must match", result, err)
		}
		if count == 5 {
			if result.FullSourceDay || result.RetireEligible {
				t.Fatal("matching partial session was incorrectly certified")
			}
		} else if !result.FullSourceDay || !result.RetireEligible || !result.CanonicalExact || len(result.BarsSHA256) != 64 {
			t.Fatal("whole source session not certified", result)
		}
	}
}
