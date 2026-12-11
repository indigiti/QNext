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
