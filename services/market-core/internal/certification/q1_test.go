package certification

import (
	"context"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/integrity"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
	qruntime "github.com/indigiti/QNext/services/market-core/internal/runtime"
	"github.com/indigiti/QNext/services/market-core/internal/stream"
	"github.com/indigiti/QNext/services/market-core/internal/synthetic"
)

func certificationHistory(t *testing.T) *history.Store {
	t.Helper()
	store := history.New(t.TempDir())
	// TempDir registers cleanup first; LIFO cleanup joins the writer
	// before the directory can be removed, including on assertion failure.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := store.CloseAsync(ctx); err != nil {
			t.Errorf("close async history: %v", err)
		}
	})
	return store
}

func flushHistory(t *testing.T, store *history.Store) {
	t.Helper()
	// Race-instrumented integration tests share CI disk bandwidth. This is a
	// durability/continuity assertion, not the separate performance gate.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := store.FlushAsync(ctx); err != nil {
		t.Fatalf("flush async history: %v (stats=%+v)", err, store.CacheStats())
	}
}

func waitHistoryLiveBoundary(t *testing.T, subscription *stream.Subscription, base time.Time) (stream.BarEvent, stream.BarEvent) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	var finalEvent stream.BarEvent
	var nextLive stream.BarEvent
	for finalEvent.Seq == 0 || nextLive.Seq == 0 {
		select {
		case event := <-subscription.Events:
			if event.Bar.Final && event.Bar.OpenTime.Equal(base) {
				finalEvent = event
			}
			if event.Bar.OpenTime.Equal(base.Add(time.Minute)) && !event.Bar.Final {
				nextLive = event
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for finalized/current 1m boundary: final=%+v live=%+v", finalEvent, nextLive)
		}
	}
	return finalEvent, nextLive
}

func TestQ1HistoryLiveContinuityAndResume(t *testing.T) {
	store := certificationHistory(t)
	broker := stream.NewBroker(64, 64)
	canonicalPipeline, err := pipeline.New(candle.New("candle-v3"), store, []string{"1m"})
	if err != nil {
		t.Fatal(err)
	}
	sink := &qruntime.MarketSink{
		Pipeline:  canonicalPipeline,
		Publisher: broker,
		DirectInstruments: map[string]bool{
			"NSE:NIFTY50": true,
		},
	}

	subscription, err := broker.Subscribe("NSE:NIFTY50", "1m", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Cancel()

	base := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	// One tick in every canonical 5s bucket plus the first tick of the next
	// minute proves the 1m history/live boundary without relying on a sparse
	// direct 1m candle.
	for i := 0; i <= 12; i++ {
		at := base.Add(time.Duration(i) * 5 * time.Second)
		tick := domain.Tick{
			InstrumentID: "NSE:NIFTY50",
			Provider:     "fixture",
			Price:        25100 + float64(i%4),
			EventTime:    at,
			ReceivedTime: at,
			Sequence:     uint64(i + 1),
			Quality:      domain.QualityGood,
		}
		if err := sink.Handle(tick); err != nil {
			t.Fatal(err)
		}
	}

	finalEvent, nextLive := waitHistoryLiveBoundary(t, subscription, base)
	flushHistory(t, store)
	bars, err := store.LoadRange("NSE:NIFTY50", "1m", base, base.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 {
		t.Fatalf("expected one finalized history bar, got %+v", bars)
	}
	if err := integrity.CheckBarContinuity(bars, "1m"); err != nil {
		t.Fatal(err)
	}
	if finalEvent.Bar.Key() != bars[0].Key() {
		t.Fatalf("history and stream disagree on finalized bar: history=%s live=%s", bars[0].Key(), finalEvent.Bar.Key())
	}
	if err := integrity.CheckHistoryLiveBoundary(bars[0], nextLive.Bar); err != nil {
		t.Fatal(err)
	}

	resumed, err := broker.SubscribeByID(finalEvent.StreamID, finalEvent.Seq)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Cancel()
	if resumed.ResyncRequired || len(resumed.Replay) == 0 {
		t.Fatalf("expected replay after final history bar, got %+v", resumed)
	}
	last := resumed.Replay[len(resumed.Replay)-1]
	if !last.Bar.OpenTime.Equal(nextLive.Bar.OpenTime) {
		t.Fatalf("resume did not preserve history/live boundary: %+v", resumed.Replay)
	}
}

func TestQ1NiftySyntheticUsesCanonicalCandleHistory(t *testing.T) {
	store := certificationHistory(t)
	broker := stream.NewBroker(128, 128)
	canonicalPipeline, err := pipeline.New(candle.New("candle-v3"), store, []string{"1m"})
	if err != nil {
		t.Fatal(err)
	}

	legs := []synthetic.LegBinding{
		{InstrumentID: "CE25000", Strike: 25000, Side: synthetic.LegCall},
		{InstrumentID: "PE25000", Strike: 25000, Side: synthetic.LegPut},
		{InstrumentID: "CE25050", Strike: 25050, Side: synthetic.LegCall},
		{InstrumentID: "PE25050", Strike: 25050, Side: synthetic.LegPut},
		{InstrumentID: "CE25100", Strike: 25100, Side: synthetic.LegCall},
		{InstrumentID: "PE25100", Strike: 25100, Side: synthetic.LegPut},
		{InstrumentID: "CE25150", Strike: 25150, Side: synthetic.LegCall},
		{InstrumentID: "PE25150", Strike: 25150, Side: synthetic.LegPut},
		{InstrumentID: "CE25200", Strike: 25200, Side: synthetic.LegCall},
		{InstrumentID: "PE25200", Strike: 25200, Side: synthetic.LegPut},
	}
	var syntheticSequence uint64
	assembler, err := synthetic.NewAssembler(synthetic.Definition{
		ID:                     "QNEXT:NIFTY-SYN",
		Version:                "nifty-syn-v1",
		MinimumValidCandidates: 3,
		MaxLegAge:              2 * time.Second,
		MaxLegTimeSkew:         time.Second,
	}, legs, func() uint64 {
		syntheticSequence++
		return syntheticSequence
	})
	if err != nil {
		t.Fatal(err)
	}

	sink := &qruntime.MarketSink{
		Pipeline:  canonicalPipeline,
		Synthetic: assembler,
		Publisher: broker,
		DirectInstruments: map[string]bool{
			"NSE:NIFTY50": true,
		},
	}

	values := map[string]float64{
		"CE25000": 160, "PE25000": 58,
		"CE25050": 128, "PE25050": 78,
		"CE25100": 101, "PE25100": 100,
		"CE25150": 74, "PE25150": 125,
		"CE25200": 55, "PE25200": 152,
	}
	base := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)

	feedRound := func(at time.Time, round int) {
		t.Helper()
		for i, leg := range legs {
			if err := sink.Handle(domain.Tick{
				InstrumentID:  leg.InstrumentID,
				Provider:      "upstox",
				Price:         values[leg.InstrumentID],
				EventTime:     at,
				ReceivedTime:  at,
				ProcessedTime: at,
				Sequence:      uint64(round*100 + i + 1),
				Quality:       domain.QualityGood,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Maintain fresh option pairs in every canonical 5s bucket. The final
	// round starts the next minute and therefore finalizes the first synthetic
	// 1m candle from twelve complete 5s children.
	for round := 0; round <= 12; round++ {
		feedRound(base.Add(time.Duration(round)*5*time.Second), round)
	}

	flushHistory(t, store)
	bars, err := store.LoadRange("QNEXT:NIFTY-SYN", "1m", base, base.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 {
		t.Fatalf("expected one finalized synthetic bar, got %+v", bars)
	}
	bar := bars[0]
	if bar.Close != 25101 || bar.SyntheticVersion != "nifty-syn-v1" {
		t.Fatalf("unexpected synthetic candle lineage/value: %+v", bar)
	}
	if bar.AuthorityProvider != synthetic.SyntheticProvider {
		t.Fatalf("unexpected synthetic authority: %+v", bar)
	}
}
