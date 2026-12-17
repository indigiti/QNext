package history

import (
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
