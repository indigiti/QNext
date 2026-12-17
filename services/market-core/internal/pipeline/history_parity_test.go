package pipeline

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func historyFixture(tf string, step time.Duration, count int) []domain.Bar {
	start := time.Date(2026, 11, 30, 3, 45, 0, 0, time.UTC)
	bars := make([]domain.Bar, count)
	for i := range bars {
		price := float64(100 + i)
		at := start.Add(time.Duration(i) * step)
		bars[i] = domain.Bar{
			InstrumentID: "QNEXT:NIFTY-SYN+", Timeframe: tf, OpenTime: at, CloseTime: at.Add(step),
			Open: price, High: price + 2, Low: price - 1, Close: price + 1, Volume: 10,
			VolumeSource: "FUTURES_PROXY", VolumeStatus: "OBSERVED", Final: true,
			Quality: domain.QualityGood, AuthorityProvider: "fixture", SourceExpiry: "2026-12-01",
			SyntheticVersion: "v1", SourceSequence: uint64(i + 1),
		}
	}
	return bars
}

func TestHistoricalIntradayParity(t *testing.T) {
	source := historyFixture("5s", 5*time.Second, 6)
	const id = "QNEXT:NIFTY-SYN+"
	bars, incomplete, err := ReconstructClosedIntraday(id, "15s", source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(bars) != 2 {
		t.Fatalf("unexpected reconstruction: %v %d %v", err, incomplete, bars)
	}
	if bars[0].Open != 100 || bars[0].High != 104 || bars[0].Low != 99 ||
		bars[0].Close != 103 || bars[0].Volume != 30 || bars[0].VolumeSource != "FUTURES_PROXY" ||
		!bars[0].Final || bars[0].SourceSequence != 3 {
		t.Fatalf("unexpected OHLCV/provenance: %+v", bars[0])
	}
	report, err := AuditHistoricalIntraday(id, "15s", source, bars, candle.New("fixture"))
	if err != nil || !report.Parity || report.MatchedBars != 2 {
		t.Fatalf("parity not certified: %+v %v", report, err)
	}
	bars[0].Volume++
	report, err = AuditHistoricalIntraday(id, "15s", source, bars, candle.New("fixture"))
	if err != nil || report.Parity || report.MismatchedBars != 1 {
		t.Fatalf("volume mismatch accepted: %+v %v", report, err)
	}
}

func TestHistoricalIntradayMissingChildren(t *testing.T) {
	source := historyFixture("5s", 5*time.Second, 6)
	const id = "QNEXT:NIFTY-SYN+"
	full, _, err := ReconstructClosedIntraday(id, "15s", source, candle.New("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	gap := append(append([]domain.Bar(nil), source[:1]...), source[2:]...)
	report, err := AuditHistoricalIntraday(id, "15s", gap, full, candle.New("fixture"))
	if err != nil || report.Parity || report.IncompleteBuckets != 1 || report.MissingSource != 1 {
		t.Fatalf("missing child accepted: %+v %v", report, err)
	}
	if _, _, err := ReconstructClosedIntraday(id, "15s", append(source, source[5]), candle.New("fixture")); err == nil {
		t.Fatal("duplicate source accepted")
	}
	report, err = AuditHistoricalIntraday(id, "15s", nil, nil, candle.New("fixture"))
	if err != nil || report.Parity {
		t.Fatal("empty data certified")
	}
}

func TestHistoricalMinuteRollupAndUnsupportedTargets(t *testing.T) {
	source := historyFixture("1m", time.Minute, 5)
	const id = "QNEXT:NIFTY-SYN+"
	bars, incomplete, err := ReconstructClosedIntraday(id, "5m", source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(bars) != 1 || bars[0].Volume != 50 || bars[0].Close != 105 {
		t.Fatalf("minute rollup: %+v %d %v", bars, incomplete, err)
	}
	for _, target := range []string{"5s", "1m", "1D", "1W", "1M"} {
		if _, _, err := ReconstructClosedIntraday(id, target, source, candle.New("fixture")); err == nil {
			t.Fatalf("unsupported target accepted: %s", target)
		}
	}
	source[2].SourceExpiry = "2026-12-08"
	bars, incomplete, err = ReconstructClosedIntraday(id, "5m", source, candle.New("fixture"))
	if err != nil || incomplete != 1 || len(bars) != 0 {
		t.Fatal("mixed expiry bucket reconstructed")
	}
}

func TestHistorical45SecondRollup(t *testing.T) {
	source := historyFixture("5s", 5*time.Second, 9)
	bars, incomplete, err := ReconstructClosedIntraday("QNEXT:NIFTY-SYN+", "45s", source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(bars) != 1 || bars[0].Volume != 90 || !bars[0].Final {
		t.Fatalf("45s reconstruction: %+v, incomplete=%d err=%v", bars, incomplete, err)
	}
}

func TestFractionalVolumeHistoricalReconstructionIsDeterministic(t *testing.T) {
	source := historyFixture("5s", 5*time.Second, 9)
	// Fractional trade volumes are order-sensitive in binary floating point.
	volumes := []float64{10000000000000000, 1, 1, 0.3, 0.01, 0.07, 0.003, 0.2, 0.09}
	var expected float64
	for i := range source {
		source[i].Volume = volumes[i]
		expected += volumes[i]
	}
	for attempt := 0; attempt < 100; attempt++ {
		bars, incomplete, err := ReconstructClosedIntraday(source[0].InstrumentID, "45s", source, candle.New("fixture"))
		if err != nil || incomplete != 0 || len(bars) != 1 || bars[0].Volume != expected {
			t.Fatalf("nondeterministic reconstruction: %+v %v", bars, err)
		}
	}
}

func TestSessionCloseFinalDoesNotCountAsIncompleteOnNextSession(t *testing.T) {
	policy := candle.New("fixture")
	engine := newSubminuteRollupEngine(policy)
	id := "NSE:NIFTY50"
	day := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	_, end := policy.InstrumentSessionBounds(id, day)
	makeBar := func(at time.Time) domain.Bar {
		return domain.Bar{InstrumentID: id, Timeframe: "5s", OpenTime: at,
			CloseTime: at.Add(5 * time.Second), Open: 100, High: 100, Low: 100, Close: 100,
			Final: true, Quality: domain.QualityGood}
	}
	var last []domain.Bar
	for i := 3; i > 0; i-- {
		bars, err := engine.Apply(makeBar(end.Add(-time.Duration(i)*5*time.Second)), "15s")
		if err != nil {
			t.Fatal(err)
		}
		last = bars
	}
	if len(last) != 1 || !last[0].Final {
		t.Fatalf("closing bucket was not finalized: %+v", last)
	}
	open, _ := policy.InstrumentSessionBounds(id, day.Add(24*time.Hour))
	if _, err := engine.Apply(makeBar(open), "15s"); err != nil {
		t.Fatal(err)
	}
	if engine.incomplete["15s"] != 0 {
		t.Fatal("complete closing bucket incorrectly counted as missing")
	}
}

func TestHistoricalReconstructionScratchResetsBetweenBuckets(t *testing.T) {
	for _, tc := range []struct {
		source string
		target string
		step   time.Duration
		count  int
		width  int
	}{
		{"5s", "15s", 5 * time.Second, 12, 3},
		{"1m", "5m", time.Minute, 20, 5},
	} {
		bars := historyFixture(tc.source, tc.step, tc.count)
		for i := range bars {
			bars[i].Volume = float64(i+1) / 7
		}
		bars[tc.width].Quality = domain.QualityDegraded
		bars[tc.width].Recovered = true
		bars[tc.width*2].SourceExpiry = "2026-12-08"
		got, incomplete, err := ReconstructClosedIntraday(bars[0].InstrumentID, tc.target, bars, candle.New("fixture"))
		if err != nil || incomplete != 1 || len(got) != 3 {
			t.Fatalf("%s: %v %d %d", tc.target, err, incomplete, len(got))
		}
		for i, index := range []int{0, 1, 3} {
			want, missing, err := ReconstructClosedIntraday(bars[0].InstrumentID, tc.target, bars[index*tc.width:(index+1)*tc.width], candle.New("fixture"))
			if err != nil || missing != 0 || len(want) != 1 || !historicalBarEqual(got[i], want[0]) {
				t.Fatalf("%s bucket %d retained prior scratch", tc.target, index)
			}
		}
	}
}

func BenchmarkReconstructClosedUTC5sDay(b *testing.B) {
	const id = "OKX:BTC-USDT-SWAP"
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	bars := make([]domain.Bar, 17280)
	for i := range bars {
		at := day.Add(time.Duration(i) * 5 * time.Second)
		price := 100 + float64(i%100)
		bars[i] = domain.Bar{InstrumentID: id, Timeframe: "5s", OpenTime: at, CloseTime: at.Add(5 * time.Second),
			Open: price, High: price + 1, Low: price - 1, Close: price, Volume: 0.123,
			Quality: domain.QualityGood, Final: true, AuthorityProvider: "okx", SourceSequence: uint64(i + 1)}
	}
	policy := candle.NewWithUTCInstruments("fixture", map[string]bool{id: true})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, incomplete, err := ReconstructClosedIntraday(id, "15s", bars, policy)
		if err != nil || incomplete != 0 || len(got) != 5760 {
			b.Fatal("full UTC day reconstruction failed")
		}
	}
}

func TestLiveRollupScratchDoesNotLeakAcrossBuckets(t *testing.T) {
	const id = "OKX:BTC-USDT-SWAP"
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	policy := candle.NewWithUTCInstruments("fixture", map[string]bool{id: true})
	sub := newSubminuteRollupEngine(policy)
	roll := newRollupEngine("candle-rollup-v2-incremental", policy)
	var five []domain.Bar
	var minute, twoMinute []domain.Bar
	for i := 0; i < 49; i++ {
		at := day.Add(time.Duration(i) * 5 * time.Second)
		price := float64(100 + i)
		source := domain.Bar{InstrumentID: id, Timeframe: "5s", OpenTime: at,
			CloseTime: at.Add(5 * time.Second), Open: price, High: price + 1, Low: price - 1,
			Close: price, Volume: float64(i+1) / 7, Final: true, Quality: domain.QualityGood, AuthorityProvider: "okx",
			SourceSequence: uint64(i + 1)}
		if i == 3 {
			source.Quality = domain.QualityDegraded
			source.Recovered = true
		}
		five = append(five, source)
		bars, err := sub.Apply(source, "1m")
		if err != nil {
			t.Fatal(err)
		}
		for _, bar := range bars {
			if bar.Final {
				minute = append(minute, bar)
				out, err := roll.Apply(bar, "2m")
				if err != nil {
					t.Fatal(err)
				}
				for _, final := range out {
					if final.Final {
						twoMinute = append(twoMinute, final)
					}
				}
			}
		}
	}
	if len(twoMinute) != 2 || !twoMinute[0].OpenTime.Equal(day) || twoMinute[0].Quality != domain.QualityDegraded || !twoMinute[0].Recovered ||
		!twoMinute[1].OpenTime.Equal(day.Add(2*time.Minute)) || twoMinute[1].Quality != domain.QualityGood || twoMinute[1].Recovered {
		t.Fatalf("rollup rollover parity: %+v", twoMinute)
	}
	if len(minute) != 4 {
		t.Fatalf("expected 4 completed minutes, got %d", len(minute))
	}
	for i, bar := range minute {
		want := five[i*12 : (i+1)*12]
		var volume float64
		for _, child := range want {
			volume += child.Volume
		}
		if bar.Open != want[0].Open || bar.Close != want[11].Close || bar.Volume != volume ||
			(i > 0 && (bar.Quality != domain.QualityGood || bar.Recovered)) {
			t.Fatalf("subminute state retained earlier bucket: %+v", bar)
		}
	}
	// Force a second minute-rollup rollover. Earlier degraded state must
	// not contaminate the next complete interval.
	next := minute[3]
	next.OpenTime = day.Add(4 * time.Minute)
	next.CloseTime = next.OpenTime.Add(time.Minute)
	out, err := roll.Apply(next, "2m")
	if err != nil || len(out) != 1 || out[0].Final || !out[0].OpenTime.Equal(next.OpenTime) || out[0].Quality != domain.QualityGood || out[0].Recovered {
		t.Fatalf("minute state retained earlier bucket: %+v %v", out, err)
	}
}

func TestAllSupportedIntradayTargetsLiveHistoricalParity(t *testing.T) {
	const id = "OKX:BTC-USDT-SWAP"
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	for _, target := range []string{"10s", "15s", "30s", "45s", "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h"} {
		t.Run(target, func(t *testing.T) {
			sourceTF, ok := HistoricalSourceTimeframe(target)
			if !ok {
				t.Fatal("missing historical source")
			}
			step, _ := candle.ParseTimeframe(sourceTF)
			duration, _ := candle.ParseTimeframe(target)
			width := int(duration / step)
			source := make([]domain.Bar, 3*width)
			policy := candle.NewWithUTCInstruments("fixture", map[string]bool{id: true})
			sub := newSubminuteRollupEngine(policy)
			roll := newRollupEngine("candle-rollup-v2-incremental", policy)
			var live []domain.Bar
			for i := range source {
				at := day.Add(time.Duration(i) * step)
				price := float64(100 + i)
				source[i] = domain.Bar{InstrumentID: id, Timeframe: sourceTF, OpenTime: at, CloseTime: at.Add(step),
					Open: price, High: price + 2, Low: price - 1, Close: price + 1, Volume: 2,
					Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture", SourceSequence: uint64(i + 1)}
				var out []domain.Bar
				var err error
				if sourceTF == "5s" {
					out, err = sub.Apply(source[i], target)
				} else {
					out, err = roll.Apply(source[i], target)
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, bar := range out {
					if bar.Final {
						live = append(live, bar)
					}
				}
			}
			report, err := AuditHistoricalIntraday(id, target, source, live, policy)
			if err != nil || !report.Parity || report.MatchedBars != 3 {
				t.Fatalf("live/historical mismatch: %+v %v", report, err)
			}
			gap := append(append([]domain.Bar(nil), source[:width]...), source[width+1:]...)
			got, incomplete, err := ReconstructClosedIntraday(id, target, gap, policy)
			if err != nil || incomplete != 1 || len(got) != 2 ||
				!historicalBarEqual(got[0], live[0]) || !historicalBarEqual(got[1], live[2]) {
				t.Fatalf("missing child affected unrelated buckets: %d %d %v", len(got), incomplete, err)
			}
		})
	}
}
