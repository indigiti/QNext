package httpapi

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

func TestBuildFiveSecondSymbolHealthShowsExactBreaks(t *testing.T) {
	start := time.Date(2026, 10, 1, 3, 45, 0, 0, time.UTC)
	result := fiveSecondSymbolHealth{
		InstrumentID: "QNEXT:NIFTY-SYN",
		Symbol:       "NIFTY-SYN",
		Expected:     6,
		Status:       "WAITING",
		Timeline:     []fiveSecondHealthSegment{},
	}
	bars := []domain.Bar{
		fiveSecondHealthBar(start, domain.QualityGood, false, false),
		fiveSecondHealthBar(start.Add(5*time.Second), domain.QualityGood, true, false),
		// 10s intentionally absent -> MISSING.
		fiveSecondHealthBar(start.Add(15*time.Second), domain.QualityDegraded, false, false),
		fiveSecondHealthBar(start.Add(20*time.Second), domain.QualityRecovered, false, true),
		fiveSecondHealthBar(start.Add(25*time.Second), domain.QualityGood, false, false),
	}

	got := buildFiveSecondSymbolHealth(result, start, start.Add(30*time.Second), bars)
	if got.Good != 2 || got.CarryForward != 1 || got.Recovered != 1 || got.Degraded != 1 || got.Missing != 1 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if got.Present != 5 || got.CompletenessPct < 83.3 || got.CompletenessPct > 83.4 {
		t.Fatalf("unexpected completeness: %+v", got)
	}
	if got.HealthyPct < 66.6 || got.HealthyPct > 66.7 {
		t.Fatalf("unexpected healthy percentage: %+v", got)
	}
	if got.Status != "CHECK" {
		t.Fatalf("expected CHECK status, got %s", got.Status)
	}
	if len(got.Timeline) != 6 {
		t.Fatalf("expected six state segments, got %+v", got.Timeline)
	}
	missing := got.Timeline[2]
	if missing.State != "MISSING" || missing.StartMS != start.Add(10*time.Second).UnixMilli() || missing.EndMS != start.Add(15*time.Second).UnixMilli() {
		t.Fatalf("missing segment did not preserve exact break: %+v", missing)
	}
}

func TestAppendFiveSecondHealthSegmentCompressesContiguousState(t *testing.T) {
	start := time.Date(2026, 10, 1, 3, 45, 0, 0, time.UTC)
	segments := []fiveSecondHealthSegment{}
	for i := 0; i < 3; i++ {
		open := start.Add(time.Duration(i) * 5 * time.Second)
		segments = appendFiveSecondHealthSegment(segments, open, open.Add(5*time.Second), "GOOD", "")
	}
	if len(segments) != 1 || segments[0].Buckets != 3 || segments[0].EndMS != start.Add(15*time.Second).UnixMilli() {
		t.Fatalf("expected contiguous GOOD buckets to compress: %+v", segments)
	}
}

func TestIncludeFiveSecondHealthInstrumentKeepsIndexAndSynthetic(t *testing.T) {
	if !includeFiveSecondHealthInstrument(symbol.Instrument{Symbol: "NIFTY", AssetClass: "index"}) {
		t.Fatal("index should be included")
	}
	if !includeFiveSecondHealthInstrument(symbol.Instrument{Symbol: "NIFTY-SYN", AssetClass: "synthetic", Synthetic: true}) {
		t.Fatal("index synthetic should be included")
	}
	if includeFiveSecondHealthInstrument(symbol.Instrument{Symbol: "RELIANCE", AssetClass: "equity"}) {
		t.Fatal("ordinary equity should not be included")
	}
}

func TestFiveSecondHealthStreamingCapability(t *testing.T) {
	for _, instrument := range []symbol.Instrument{
		{ID: "OKX:XAU-USDT-SWAP", AssetClass: "commodity", DataMode: "stream"},
		{ID: "FUTURE:ABC", AssetClass: "equity", DataMode: "stream"},
	} {
		if !includeFiveSecondHealthInstrument(instrument) {
			t.Fatalf("streaming instrument excluded: %s", instrument.ID)
		}
		if legacyFiveSecondHealthInstrument(instrument) {
			t.Fatalf("unfiltered legacy request would scan %s", instrument.ID)
		}
	}
	if includeFiveSecondHealthInstrument(symbol.Instrument{AssetClass: "index", DataMode: "minute"}) {
		t.Fatal("minute-only instrument cannot provide 5s")
	}
}

func fiveSecondHealthBar(open time.Time, quality domain.Quality, carry, recovered bool) domain.Bar {
	return domain.Bar{
		InstrumentID: "QNEXT:NIFTY-SYN",
		Timeframe:    "5s",
		OpenTime:     open,
		CloseTime:    open.Add(5 * time.Second),
		Final:        true,
		Quality:      quality,
		CarryForward: carry,
		Recovered:    recovered,
	}
}

func TestFiveSecondHealthIgnoresMisalignedAndUsesLatestRevision(t *testing.T) {
	start := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	old := fiveSecondHealthBar(start, domain.QualityGood, false, false)
	corrected := old
	corrected.Revision = 2
	corrected.Quality = domain.QualityDegraded
	misaligned := fiveSecondHealthBar(start.Add(6*time.Second), domain.QualityGood, false, false)
	got := buildFiveSecondSymbolHealth(fiveSecondSymbolHealth{Expected: 2}, start, start.Add(10*time.Second), []domain.Bar{corrected, old, misaligned})
	if got.Present != 1 || got.Degraded != 1 || got.Missing != 1 || got.LastFiveSecondMS != start.UnixMilli() {
		t.Fatalf("invalid slot or revision counted: %+v", got)
	}
}

func TestFiveSecondHealthSplitSessionExcludesBreak(t *testing.T) {
	start := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	second := start.Add(time.Hour)
	windows := []marketcalendar.Window{
		{Start: start, End: start.Add(10 * time.Second)},
		{Start: second, End: second.Add(10 * time.Second)},
	}
	bars := []domain.Bar{
		fiveSecondHealthBar(start, domain.QualityGood, false, false),
		fiveSecondHealthBar(start.Add(5*time.Second), domain.QualityGood, false, false),
		fiveSecondHealthBar(second, domain.QualityGood, false, false),
	}
	got := buildFiveSecondWindows(fiveSecondSymbolHealth{}, windows, second.Add(-time.Minute), bars)
	if got.SessionState != "BREAK" || got.Expected != 2 || got.Missing != 0 || got.Status != "HEALTHY" {
		t.Fatalf("recess counted as missing: %+v", got)
	}
	got = buildFiveSecondWindows(fiveSecondSymbolHealth{}, windows, second.Add(time.Second), bars)
	if got.SessionState != "OPEN" || got.Expected != 2 {
		t.Fatalf("first forming bucket counted: %+v", got)
	}
	got = buildFiveSecondWindows(fiveSecondSymbolHealth{}, windows, second.Add(10*time.Second), bars)
	if got.SessionState != "CLOSED" || got.Expected != 4 || got.Missing != 1 || got.Present != 3 || len(got.Timeline) != 3 {
		t.Fatalf("incorrect split session totals: %+v", got)
	}
}

func TestFiveSecondHealthRejectsUnverifiedQualityAndWrongIdentity(t *testing.T) {
	start := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	unknown := fiveSecondHealthBar(start, "", false, false)
	degraded := fiveSecondHealthBar(start.Add(5*time.Second), domain.QualityDegraded, true, true)
	wrong := fiveSecondHealthBar(start.Add(10*time.Second), domain.QualityGood, false, false)
	wrong.InstrumentID = "OTHER:ID"
	got := buildFiveSecondSymbolHealth(fiveSecondSymbolHealth{InstrumentID: unknown.InstrumentID, Expected: 3}, start, start.Add(15*time.Second), []domain.Bar{unknown, degraded, wrong})
	if got.Degraded != 2 || got.Missing != 1 || got.Good != 0 || got.Status != "CHECK" {
		t.Fatalf("false healthy evidence: %+v", got)
	}
}
