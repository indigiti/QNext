package pipeline

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
)

type syncHistoryWriter struct {
	store *history.Store
}

func (w syncHistoryWriter) AppendBar(bar domain.Bar) error {
	return w.store.AppendBar(bar)
}

type dualHistoryWriter struct {
	syncCalls  int
	asyncCalls int
}

func (w *dualHistoryWriter) AppendBar(domain.Bar) error {
	w.syncCalls++
	return nil
}

func (w *dualHistoryWriter) AppendBarAsync(domain.Bar) error {
	w.asyncCalls++
	return nil
}

func pipelineTick(at string, price float64, sequence uint64) domain.Tick {
	ts, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	return domain.Tick{
		InstrumentID: "NSE:NIFTY50",
		Provider:     "fixture",
		Price:        price,
		EventTime:    ts,
		ReceivedTime: ts,
		Sequence:     sequence,
		Quality:      domain.QualityGood,
	}
}

func applyFiveSecondSeries(t *testing.T, pipe *Pipeline, start time.Time, count int, startPrice float64) {
	t.Helper()
	for i := 0; i < count; i++ {
		tick := domain.Tick{
			InstrumentID: "NSE:NIFTY50",
			Provider:     "fixture",
			Price:        startPrice + float64(i),
			EventTime:    start.Add(time.Duration(i) * 5 * time.Second),
			ReceivedTime: start.Add(time.Duration(i) * 5 * time.Second),
			Sequence:     uint64(i + 1),
			Quality:      domain.QualityGood,
		}
		if _, err := pipe.ApplyTick(tick); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPipelinePersistsOnlyFinalizedBars(t *testing.T) {
	store := history.New(t.TempDir())
	pipe, err := New(candle.New("candle-v3"), syncHistoryWriter{store: store}, []string{"30s", "1m"})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	applyFiveSecondSeries(t, pipe, start, 7, 25100)

	day := time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC)
	bars5s, err := store.LoadDay("NSE:NIFTY50", "5s", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars5s) != 6 {
		t.Fatalf("expected six finalized canonical 5s bars, got %d", len(bars5s))
	}
	bars30s, err := store.LoadDay("NSE:NIFTY50", "30s", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars30s) != 1 || !bars30s[0].Final {
		t.Fatalf("expected one finalized 30s bar, got %+v", bars30s)
	}
	if bars30s[0].Open != 25100 || bars30s[0].High != 25105 || bars30s[0].Close != 25105 {
		t.Fatalf("unexpected canonical 30s rollup: %+v", bars30s[0])
	}
	if bars30s[0].CandleEngineVersion != subminuteRollupVersion {
		t.Fatalf("unexpected subminute lineage %q", bars30s[0].CandleEngineVersion)
	}

	bars1m, err := store.LoadDay("NSE:NIFTY50", "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars1m) != 0 {
		t.Fatalf("expected no finalized 1m bars yet, got %+v", bars1m)
	}
}

func TestPipelineDoesNotFinalizeSubminuteWithMissingFiveSecondChild(t *testing.T) {
	store := history.New(t.TempDir())
	pipe, err := New(candle.New("candle-v3"), syncHistoryWriter{store: store}, []string{"15s", "30s", "1m"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tick := range []domain.Tick{
		pipelineTick("2026-09-24T03:45:00Z", 100, 1),
		pipelineTick("2026-09-24T03:45:05Z", 101, 2),
		// 03:45:10 is deliberately absent.
		pipelineTick("2026-09-24T03:45:15Z", 103, 3),
	} {
		if _, err := pipe.ApplyTick(tick); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC)
	bars, err := store.LoadDay("NSE:NIFTY50", "15s", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 0 {
		t.Fatalf("missing 5s child must not fabricate a 15s final: %+v", bars)
	}
	if got := pipe.SubminuteSnapshot().IncompleteBuckets["15s"]; got != 1 {
		t.Fatalf("expected one incomplete 15s bucket, got %d", got)
	}
}

func TestPipelineClockCarryBuildsExactDerivedBar(t *testing.T) {
	store := history.New(t.TempDir())
	pipe, err := New(candle.New("candle-v3"), syncHistoryWriter{store: store}, []string{"15s", "30s", "1m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pipe.ApplyTick(pipelineTick("2026-09-24T03:45:00Z", 100, 1)); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 24, 3, 45, 16, 0, time.UTC)
	if _, err := pipe.AdvanceClock(at, func(string, domain.Tick, time.Time) bool { return true }); err != nil {
		t.Fatal(err)
	}

	day := time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC)
	bars, err := store.LoadDay("NSE:NIFTY50", "15s", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 || !bars[0].Final || bars[0].Open != 100 || bars[0].Close != 100 {
		t.Fatalf("unexpected carry-built 15s candle: %+v", bars)
	}
	if !bars[0].CarryForward {
		t.Fatal("derived candle should preserve carry-forward lineage")
	}
	stats := pipe.SubminuteSnapshot()
	if stats.CarryForwardFinals < 2 {
		t.Fatalf("expected finalized carry-forward 5s bars, got %+v", stats)
	}
}

func TestPipelinePrefersAsyncHistoryForFinalBars(t *testing.T) {
	writer := &dualHistoryWriter{}
	pipe := &Pipeline{history: writer}
	bar := domain.Bar{
		InstrumentID: "NSE:NIFTY50",
		Timeframe:    "30s",
		OpenTime:     time.Date(2026, 9, 30, 3, 45, 0, 0, time.UTC),
		Final:        true,
	}
	if err := pipe.persistFinal(bar); err != nil {
		t.Fatal(err)
	}
	if writer.asyncCalls != 1 || writer.syncCalls != 0 {
		t.Fatalf("expected async persistence only, got async=%d sync=%d", writer.asyncCalls, writer.syncCalls)
	}
}

func TestPipelineRejectsUnsupportedTimeframe(t *testing.T) {
	_, err := New(candle.New("candle-v1"), nil, []string{"7h"})
	if err == nil {
		t.Fatal("expected unsupported timeframe to fail")
	}
}

func TestPipelineRollsUpTwoMinuteBarsFromCanonicalFiveSecondMinute(t *testing.T) {
	store := history.New(t.TempDir())
	pipe, err := New(candle.New("candle-v3"), syncHistoryWriter{store: store}, []string{"1m", "2m"})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	// 25 ticks include the first 5s bucket of the next 2m interval, which
	// causes both complete 1m children and the previous 2m bucket to finalize.
	applyFiveSecondSeries(t, pipe, start, 25, 25100)

	day := time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC)
	bars, err := store.LoadDay("NSE:NIFTY50", "2m", day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 {
		t.Fatalf("expected one finalized 2m rollup, got %+v", bars)
	}
	got := bars[0]
	if !got.Final || got.Open != 25100 || got.High != 25123 || got.Close != 25123 {
		t.Fatalf("unexpected 2m rollup: %+v", got)
	}
	if got.CandleEngineVersion != "candle-rollup-v2-incremental" {
		t.Fatalf("expected minute rollup engine version, got %q", got.CandleEngineVersion)
	}
}

func TestPipelineRequiresCanonicalMinuteForDerivedIntervals(t *testing.T) {
	_, err := New(candle.New("candle-v3"), nil, []string{"15s", "2m"})
	if err == nil {
		t.Fatal("expected 1m requirement for derived intervals")
	}
}

func TestPipelineIgnoresPostCloseTicksWithoutRestartOrFakeBar(t *testing.T) {
	store := history.New(t.TempDir())
	p, err := New(candle.New("session-boundary-test"), syncHistoryWriter{store: store}, []string{"15s", "30s", "1m", "3m"})
	if err != nil {
		t.Fatal(err)
	}

	for i, value := range []string{
		"2026-10-13T15:29:55+05:30",
		"2026-10-13T15:30:00+05:30",
		"2026-10-13T15:30:05+05:30",
		"2026-10-13T23:00:00+05:30",
		"2026-10-14T08:59:55+05:30",
		"2026-10-14T09:15:00+05:30",
	} {
		at, _ := time.Parse(time.RFC3339, value)
		tick := domain.Tick{
			InstrumentID: "NSE:NIFTY50",
			Provider:     "upstox",
			Price:        25000 + float64(i),
			EventTime:    at,
			ReceivedTime: at,
			Quality:      domain.QualityGood,
			Sequence:     uint64(i + 1),
		}
		if _, err := p.ApplyTick(tick); err != nil {
			t.Fatalf("tick %s disconnected pipeline: %v", value, err)
		}
	}
	if got := p.SubminuteSnapshot().OutOfSessionTicks; got != 4 {
		t.Fatalf("out-of-session ticks=%d, want 4", got)
	}
	if last := p.lastTicks["NSE:NIFTY50"]; !last.EventTime.Equal(time.Date(2026, 10, 14, 3, 45, 0, 0, time.UTC)) {
		t.Fatalf("next-session tick was not accepted: %+v", last)
	}
	if _, err := p.AdvanceClock(time.Date(2026, 10, 14, 3, 45, 5, 0, time.UTC), nil); err != nil {
		t.Fatalf("clock after new session: %v", err)
	}
}

func TestPipelineMissingIntegrityStopsAtSessionClose(t *testing.T) {
	p, err := New(candle.New("session-boundary-test"), nil, []string{"15s", "30s", "1m"})
	if err != nil {
		t.Fatal(err)
	}
	start, _ := time.Parse(time.RFC3339, "2026-10-13T15:29:00+05:30")
	if _, err := p.ApplyTick(domain.Tick{
		InstrumentID: "NSE:NIFTY50",
		Provider:     "upstox",
		Price:        25000,
		EventTime:    start,
		ReceivedTime: start,
		Quality:      domain.QualityGood,
	}); err != nil {
		t.Fatal(err)
	}
	closeAt, _ := time.Parse(time.RFC3339, "2026-10-13T15:30:00+05:30")
	for _, at := range []time.Time{closeAt, closeAt.Add(30 * time.Second), closeAt.Add(8 * time.Hour), closeAt.Add(24 * time.Hour)} {
		if _, err := p.AdvanceClock(at, func(string, domain.Tick, time.Time) bool { return false }); err != nil {
			t.Fatalf("advance at %s: %v", at, err)
		}
	}
	snapshot := p.SubminuteSnapshot()
	if got := snapshot.Integrity.Counts[IntegrityMissing]; got != 11 {
		t.Fatalf("expected exactly 11 in-session absent buckets, got %d", got)
	}
	if latest := snapshot.Integrity.Latest["NSE:NIFTY50"]; latest.CloseTimeMS > closeAt.UnixMilli() {
		t.Fatalf("missing-bucket accounting crossed session close: %+v", latest)
	}
	if snapshot.ClockAdvanceCalls != 4 {
		t.Fatalf("wrong clock advances: %d", snapshot.ClockAdvanceCalls)
	}
}

func TestPipelineVolumeOverlayIgnoresPostClose(t *testing.T) {
	p, err := New(candle.New("session-boundary-test"), nil, []string{"15s", "30s", "1m"})
	if err != nil {
		t.Fatal(err)
	}
	at, _ := time.Parse(time.RFC3339, "2026-10-13T15:30:05+05:30")
	out, err := p.ApplyVolume(domain.Tick{InstrumentID: "NSE:NIFTY50", EventTime: at, Quantity: 50})
	if err != nil || len(out) != 0 {
		t.Fatalf("out-of-session volume caused bars=%+v err=%v", out, err)
	}
	if got := p.SubminuteSnapshot().OutOfSessionVolume; got != 1 {
		t.Fatalf("out-of-session volume counter = %d, want 1", got)
	}
}

func TestContinuousMissingIntegrityRunIsNotRecounted(t *testing.T) {
	const id = "FIXTURE:BTC-USDT"
	engine := candle.NewWithUTCInstruments("test", map[string]bool{id: true})
	p, err := New(engine, nil, []string{"5s"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	_, err = p.ApplyTick(domain.Tick{InstrumentID: id, Provider: "fixture", Price: 100, EventTime: at, Quality: domain.QualityGood})
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []time.Time{at.Add(23 * time.Hour), at.Add(23 * time.Hour), at.Add(48 * time.Hour)} {
		if _, err := p.AdvanceClock(sample, func(string, domain.Tick, time.Time) bool { return false }); err != nil {
			t.Fatal(err)
		}
	}
	if got := p.integrity.counts[IntegrityMissing]; got != 17279 {
		t.Fatalf("missing run count=%d, want 17279", got)
	}
}

func TestOptInOneSecondClockDoesNotChangeCanonicalFiveSecondHistory(t *testing.T) {
	start := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	var baseline []domain.Bar
	for _, enabled := range []bool{false, true} {
		store := history.New(t.TempDir())
		timeframes := []string{"5s", "1m"}
		if enabled {
			timeframes = append(timeframes, "1s")
		}
		p, err := New(candle.New("fixture"), syncHistoryWriter{store: store}, timeframes)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 65; i++ {
			at := start.Add(time.Duration(i) * time.Second)
			tick := pipelineTick(at.Format(time.RFC3339), 100+float64(i), uint64(i+1))
			if _, err := p.ApplyTick(tick); err != nil {
				t.Fatal(err)
			}
			if _, err := p.AdvanceClock(at.Add(time.Second), func(string, domain.Tick, time.Time) bool { return true }); err != nil {
				t.Fatal(err)
			}
		}
		one, err := store.LoadDay("NSE:NIFTY50", "1s", start)
		if err != nil {
			t.Fatal(err)
		}
		if enabled && len(one) != 65 || !enabled && len(one) != 0 {
			t.Fatalf("enabled=%t: unexpected 1s count %d", enabled, len(one))
		}
		five, err := store.LoadDay("NSE:NIFTY50", "5s", start)
		if err != nil || len(five) != 13 {
			t.Fatalf("5s count=%d err=%v", len(five), err)
		}
		if !enabled {
			baseline = five
		} else {
			for i, bar := range five {
				if !historicalBarEqual(baseline[i], bar) {
					t.Fatalf("1s changed canonical 5s at index %d", i)
				}
			}
			if p.SubminuteSnapshot().FinalizedByInterval["1s"] != 65 {
				t.Fatal("1s finalized counter incorrect")
			}
		}
	}
}

func TestOneSecondUnhealthyClockDoesNotFillGap(t *testing.T) {
	store := history.New(t.TempDir())
	p, err := New(candle.New("fixture"), syncHistoryWriter{store: store}, []string{"1s", "5s", "1m"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	if _, err := p.ApplyTick(pipelineTick(start.Format(time.RFC3339), 100, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AdvanceClock(start.Add(4*time.Second), func(string, domain.Tick, time.Time) bool { return false }); err != nil {
		t.Fatal(err)
	}
	bars, err := store.LoadDay("NSE:NIFTY50", "1s", start)
	if err != nil || len(bars) != 1 || !bars[0].Final || bars[0].CarryForward {
		t.Fatalf("unhealthy source must not fabricate 1s candles: %+v err=%v", bars, err)
	}
}

func TestDirectDerivedOnlyPersistencePreservesLiveAndHistory(t *testing.T) {
	store := history.New(t.TempDir())
	id := "OKX:BTC-USDT-SWAP"
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	ids := map[string]bool{id: true}
	p, err := New(candle.NewWithUTCInstruments("fixture", ids), syncHistoryWriter{store: store}, []string{"1s", "5s", "15s", "30s", "1m", "2m"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnableDerivedOnlyPersistence(day); err != nil {
		t.Fatal(err)
	}
	start := day.Add(12 * time.Hour)
	live := map[string]domain.Bar{}
	for i := 0; i <= 24; i++ {
		at := start.Add(time.Duration(i) * 5 * time.Second)
		bars, err := p.ApplyTick(domain.Tick{InstrumentID: id, Provider: "fixture",
			EventTime: at, ReceivedTime: at, Price: float64(100 + i), Quantity: 2,
			Sequence: uint64(i + 1), Quality: domain.QualityGood})
		if err != nil {
			t.Fatal(err)
		}
		for _, bar := range bars {
			if bar.Final && bar.OpenTime.Equal(start) {
				live[bar.Timeframe] = bar
			}
		}
	}
	for _, tf := range []string{"1s", "5s", "1m"} {
		bars, err := store.LoadDay(id, tf, day)
		if err != nil || len(bars) == 0 {
			t.Fatalf("canonical persistence missing: %s %v", tf, err)
		}
	}
	reader := history.NewDerivedReaderWithUTCInstruments(store, HistoricalSourceTimeframe, ReconstructClosedIntraday, ids)
	if err := reader.EnableUTCPartialTargetsFrom(day); err != nil {
		t.Fatal(err)
	}
	for _, tf := range []string{"15s", "30s", "2m"} {
		persisted, err := store.LoadDay(id, tf, day)
		if err != nil || len(persisted) != 0 {
			t.Fatalf("unexpected derived persistence: %s %d %v", tf, len(persisted), err)
		}
		got, err := reader.LoadRange(id, tf, start, start.Add(time.Second))
		want, ok := live[tf]
		if !ok || err != nil || len(got) != 1 || !historicalBarEqual(want, got[0]) {
			t.Fatalf("live and reconstructed %s differ: live=%+v history=%+v err=%v", tf, want, got, err)
		}
	}
	// Preserve an explicit fallback correction on a mixed cutover day.
	corrected := live["15s"]
	corrected.Revision = 1
	corrected.Corrected = true
	corrected.Close = 101
	if err := p.persistFinal(corrected); err != nil {
		t.Fatal(err)
	}
	got, err := reader.LoadRange(id, "15s", start, start.Add(30*time.Second))
	if err != nil || len(got) != 2 || got[0].Revision != 1 || got[0].Close != 101 || got[1].Revision != 0 {
		t.Fatalf("fallback correction must coexist with reconstructed missing buckets: %+v %v", got, err)
	}
}

func TestDerivedOnlyPersistenceRequiresCanonicalSources(t *testing.T) {
	day := time.Now().UTC().Truncate(24 * time.Hour)
	p, err := New(candle.New("fixture"), nil, []string{"5s", "15s"})
	if err != nil {
		t.Fatal(err)
	}
	if p.EnableDerivedOnlyPersistence(day) == nil {
		t.Fatal("cutover without canonical minute accepted")
	}
	p, err = New(candle.New("fixture"), nil, []string{"1m", "15s"})
	if err != nil {
		t.Fatal(err)
	}
	if p.EnableDerivedOnlyPersistence(day.Add(time.Minute)) == nil {
		t.Fatal("non-UTC-day cutover accepted")
	}
}

func TestDerivedPersistenceDoesNotExtendToNewProvider(t *testing.T) {
	day := time.Now().UTC().Truncate(24 * time.Hour)
	p := &Pipeline{hasCanonical5s: true, subminuteDerived: []string{"1m"}}
	ids := map[string]bool{"OKX:BTC-USDT-SWAP": true}
	if err := p.EnableDerivedOnlyPersistence(day, ids); err != nil {
		t.Fatal(err)
	}
	ids["BITUNIX:BTCUSDT"] = true
	bar := domain.Bar{InstrumentID: "OKX:BTC-USDT-SWAP", OpenTime: day, Timeframe: "15s", Final: true, Quality: domain.QualityGood}
	if !p.omitDerivedFinal(bar) {
		t.Fatal("certified OKX omission disabled")
	}
	bar.InstrumentID = "BITUNIX:BTCUSDT"
	if p.omitDerivedFinal(bar) {
		t.Fatal("new provider inherited unverified persistence cutover")
	}
}

func TestCanonicalSecondRollupsPreserveHistoryAndParity(t *testing.T) {
	store := history.New(t.TempDir())
	p, err := New(candle.New("fixture"), syncHistoryWriter{store: store}, []string{"5s", "10s", "45s", "1m"})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if err := p.EnableDerivedOnlyPersistence(day); err != nil {
		t.Fatal(err)
	}
	applyFiveSecondSeries(t, p, day.Add(3*time.Hour+45*time.Minute), 10, 100)
	source, err := store.LoadDay("NSE:NIFTY50", "5s", day)
	if err != nil || len(source) != 9 {
		t.Fatalf("canonical source: %d %v", len(source), err)
	}
	for _, tf := range []string{"10s", "45s"} {
		got, err := store.LoadDay("NSE:NIFTY50", tf, day)
		if err != nil || len(got) == 0 {
			t.Fatalf("protected target %s missing: %v", tf, err)
		}
		want, _, err := ReconstructClosedIntraday("NSE:NIFTY50", tf, source, candle.New("fixture"))
		if err != nil || len(want) != len(got) {
			t.Fatalf("reconstruction %s: %d != %d %v", tf, len(want), len(got), err)
		}
		for i := range got {
			if !historicalBarEqual(got[i], want[i]) {
				t.Fatalf("%s live/history mismatch: %+v %+v", tf, got[i], want[i])
			}
		}
	}
}

func TestCanonicalSecondRollupsAddHiddenSource(t *testing.T) {
	p, err := New(candle.New("fixture"), nil, []string{"10s", "45s"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnableCanonicalSecondRollups(); err != nil {
		t.Fatal(err)
	}
	if len(p.direct) != 1 || p.direct[0] != "5s" || len(p.subminuteDerived) != 2 {
		t.Fatal("missing hidden canonical source or duplicated derived lane")
	}
}

func TestClockFinalizesCompleteMinuteWithoutNextTick(t *testing.T) {
	store := history.New(t.TempDir())
	pipe, err := New(candle.New("candle-v3"), syncHistoryWriter{store: store}, []string{"1s", "5s", "15s", "1m", "2m"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	applyFiveSecondSeries(t, pipe, start, 24, 25100)
	if _, err := pipe.AdvanceClock(start.Add(2*time.Minute), func(string, domain.Tick, time.Time) bool { return false }); err != nil {
		t.Fatal(err)
	}
	for tf, count := range map[string]int{"5s": 24, "15s": 8, "1m": 2, "2m": 1} {
		bars, err := store.LoadDay("NSE:NIFTY50", tf, start)
		if err != nil || len(bars) != count || !bars[len(bars)-1].Final || !bars[len(bars)-1].CloseTime.Equal(start.Add(2*time.Minute)) {
			t.Fatalf("%s: expected %d complete finals, got %+v %v", tf, count, bars, err)
		}
	}
}
