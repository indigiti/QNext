package history

import (
	"errors"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func TestCertifiedCalendarFallbackRequiresEverySession(t *testing.T) {
	store := New(t.TempDir())
	calendars := marketcalendar.DefaultRegistry()
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	reader.RegisterCalendarInstruments(calendars, map[string]string{"NSE:TEST": "NSE_EQ"})
	loc := time.FixedZone("IST", 19800)
	open := time.Date(2026, 10, 19, 0, 0, 0, 0, loc)
	end := open.AddDate(0, 0, 7)
	// Tuesday Oct 20 is a certified NSE holiday. Wednesday through
	// Friday and Monday must all exist, with no synthetic holiday bars.
	for _, offset := range []int{0, 2, 3} {
		day := open.AddDate(0, 0, offset)
		bar := domain.Bar{InstrumentID: "NSE:TEST", Timeframe: "1D", OpenTime: day.UTC(), CloseTime: day.AddDate(0, 0, 1).UTC(),
			Open: 100, High: 105, Low: 99, Close: 104, Volume: 5, Final: true, AuthorityProvider: "fixture", Quality: domain.QualityGood}
		if err := store.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
	}
	if bars, err := reader.LoadRange("NSE:TEST", "1W", open, end); err != nil || len(bars) != 0 {
		t.Fatalf("partial week reconstructed: %v %v", bars, err)
	}
	day := open.AddDate(0, 0, 4)
	bar := domain.Bar{InstrumentID: "NSE:TEST", Timeframe: "1D", OpenTime: day.UTC(), CloseTime: day.AddDate(0, 0, 1).UTC(),
		Open: 100, High: 107, Low: 98, Close: 106, Volume: 7, Final: true, AuthorityProvider: "fixture", Quality: domain.QualityGood}
	if err := store.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.LoadRange("NSE:TEST", "1W", open, end)
	if err != nil || len(bars) != 1 || bars[0].Volume != 22 || bars[0].High != 107 || bars[0].Close != 106 {
		t.Fatalf("complete certified week: %v %v", bars, err)
	}
	if !partitionMissing(store.dayPath("NSE:TEST", "1W", open)) {
		t.Fatal("read-only calendar fallback wrote history")
	}
	corrected := bars[0]
	corrected.Revision++
	corrected.Volume = 100
	if err := store.AppendBar(corrected); err != nil {
		t.Fatal(err)
	}
	bars, err = reader.LoadRange("NSE:TEST", "1W", open, end)
	if err != nil || len(bars) != 1 || bars[0].Revision != 1 || bars[0].Volume != 100 {
		t.Fatal("stored weekly authority lost", err)
	}
}

func TestSplitSessionWeeklyReconstructionDoesNotDoubleVolume(t *testing.T) {
	store := New(t.TempDir())
	cal := marketcalendar.NewRegistry()
	def := marketcalendar.Definition{ID: "TEST_SPLIT", Version: "fixture", Timezone: "UTC",
		SupportedFrom: "2026-01-01", SupportedTo: "2027-01-01",
		RegularWindows: []marketcalendar.SessionWindow{{OpenMinute: 540, CloseMinute: 720}, {OpenMinute: 780, CloseMinute: 960}}}
	if err := cal.Register(def); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	id := "TEST:ABC"
	reader.RegisterCalendarInstruments(cal, map[string]string{id: def.ID})
	start := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		at := start.AddDate(0, 0, i)
		if err := store.AppendBar(domain.Bar{InstrumentID: id, Timeframe: "1D", OpenTime: at, CloseTime: at.AddDate(0, 0, 1),
			Open: 100, High: 105, Low: 99, Close: 104, Volume: 5, Final: true, AuthorityProvider: "fixture", Quality: domain.QualityGood}); err != nil {
			t.Fatal(err)
		}
	}
	bars, err := reader.LoadRange(id, "1W", start, start.AddDate(0, 0, 7))
	if err != nil || len(bars) != 1 || bars[0].Volume != 25 {
		t.Fatalf("split-session daily bars counted twice: %+v %v", bars, err)
	}
}

func TestSplitSessionDailyRequiresBothUTCPartitions(t *testing.T) {
	store := New(t.TempDir())
	cal := marketcalendar.NewRegistry()
	def := marketcalendar.Definition{ID: "TEST_TOKYO", Version: "fixture", Timezone: "Asia/Tokyo",
		SupportedFrom: "2026-01-01", SupportedTo: "2027-01-01",
		RegularWindows: []marketcalendar.SessionWindow{{OpenMinute: 0, CloseMinute: 2}, {OpenMinute: 540, CloseMinute: 542}}}
	if err := cal.Register(def); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	id := "TEST:ABC"
	reader.RegisterCalendarInstruments(cal, map[string]string{id: def.ID})
	loc, err := time.LoadLocation(def.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 19, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	var children []domain.Bar
	for i, offset := range []time.Duration{0, time.Minute, 9 * time.Hour, 9*time.Hour + time.Minute} {
		at := start.Add(offset).UTC()
		price := float64(100 + i)
		children = append(children, domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at, CloseTime: at.Add(time.Minute),
			Open: price, High: price + 1, Low: price - 1, Close: price, Volume: 5, Final: true,
			AuthorityProvider: "fixture", Quality: domain.QualityGood})
	}
	for _, bar := range children[:3] {
		if err := store.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
	}
	if bars, err := reader.LoadRange(id, "1D", start, end); err != nil || len(bars) != 0 {
		t.Fatalf("missing second-session child accepted: %+v %v", bars, err)
	}
	if err := store.AppendBar(children[3]); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.LoadRange(id, "1D", start, end)
	if err != nil || len(bars) != 1 || bars[0].Volume != 20 || bars[0].Open != 100 ||
		bars[0].High != 104 || bars[0].Low != 99 || bars[0].Close != 103 ||
		!bars[0].OpenTime.Equal(start) || !bars[0].CloseTime.Equal(end) {
		t.Fatalf("split session daily parity: %+v %v", bars, err)
	}
	// Read the first partition, then simulate a durable correction before
	// a second window reads it. Mixed source identities must be rejected.
	budget := int64(derivedMaxSourceBytes)
	sources := make(map[string]derivedSourceIdentity)
	if _, err := reader.readCalendarSource(id, "1m", children[0].OpenTime, children[0].CloseTime, &budget, sources); err != nil {
		t.Fatal(err)
	}
	correction := children[0]
	correction.Revision++
	correction.Volume += 10
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.readCalendarSource(id, "1m", children[1].OpenTime, children[1].CloseTime, &budget, sources); !errors.Is(err, errDerivedSourceChanged) {
		t.Fatalf("mixed partition revisions accepted: %v", err)
	}
	bars, err = reader.LoadRange(id, "1D", start, end)
	if err != nil || len(bars) != 1 || bars[0].Volume != 30 {
		t.Fatalf("daily correction not reflected: %+v %v", bars, err)
	}
}
