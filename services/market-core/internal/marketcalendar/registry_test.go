package marketcalendar

import (
	"testing"
	"time"
)

func TestNSECalendarSkipsWeekendAndCertifiedHoliday(t *testing.T) {
	registry := DefaultRegistry()
	from := time.Date(2026, 9, 11, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC)

	windows, definition, err := registry.Windows("NSE_EQ", from, to, SessionRegular)
	if err != nil {
		t.Fatal(err)
	}
	if definition.Version != "nse-equities-2026-v1" {
		t.Fatalf("unexpected calendar version: %s", definition.Version)
	}
	if len(windows) != 2 {
		t.Fatalf("expected Friday and Tuesday windows only, got %+v", windows)
	}

	location, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	first := windows[0].Start.In(location)
	if first.Weekday() != time.Friday || first.Hour() != 9 || first.Minute() != 15 {
		t.Fatalf("unexpected first session start: %v", first)
	}
	second := windows[1].Start.In(location)
	if second.Weekday() != time.Tuesday {
		t.Fatalf("expected Tuesday after Ganesh Chaturthi closure, got %v", second)
	}
}

func TestNSECalendarFailsClosedOutsideCertifiedYear(t *testing.T) {
	registry := DefaultRegistry()
	_, _, err := registry.Windows(
		"NSE_EQ",
		time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		SessionRegular,
	)
	if err == nil {
		t.Fatal("expected unsupported calendar range to fail")
	}
}

func TestRegistryCalendarSnapshotsDoNotAliasCallerMaps(t *testing.T) {
	reg := NewRegistry()
	def := NSEEquities2026()
	if err := reg.Register(def); err != nil {
		t.Fatal(err)
	}
	delete(def.ClosedDates, "2026-12-25")
	got, ok := reg.Definition(def.ID)
	if !ok || got.ClosedDates["2026-12-25"] == "" {
		t.Fatal("caller changed registered calendar")
	}
	delete(got.ClosedDates, "2026-12-25")
	got, _ = reg.Definition(def.ID)
	if got.ClosedDates["2026-12-25"] == "" {
		t.Fatal("returned definition changed registered calendar")
	}
}

func TestRegisteredSplitSessionAndWeekdayFullDay(t *testing.T) {
	reg := NewRegistry()
	def := Definition{ID: "TEST_SPLIT", Version: "fixture", Timezone: "UTC",
		SupportedFrom: "2026-01-01", SupportedTo: "2027-01-01",
		RegularWindows: []SessionWindow{{OpenMinute: 540, CloseMinute: 720}, {OpenMinute: 780, CloseMinute: 960}}}
	if err := reg.Register(def); err != nil {
		t.Fatal(err)
	}
	def.RegularWindows[0].OpenMinute = 0
	start := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	windows, _, err := reg.Windows(def.ID, start, start.Add(24*time.Hour), SessionRegular)
	if err != nil || len(windows) != 2 || windows[0].Start.Hour() != 9 || windows[1].Start.Hour() != 13 {
		t.Fatalf("split calendar mismatch: %+v %v", windows, err)
	}
	def.ID = "TEST_24_5"
	def.RegularWindows = []SessionWindow{{OpenMinute: 0, CloseMinute: 1440}}
	if err := reg.Register(def); err != nil {
		t.Fatal(err)
	}
	windows, _, err = reg.Windows(def.ID, start, start.Add(4*24*time.Hour), SessionRegular)
	if err != nil || len(windows) != 2 || windows[0].End.Sub(windows[0].Start) != 24*time.Hour {
		t.Fatalf("weekday full-day calendar mismatch: %+v %v", windows, err)
	}
	def.ID = "TEST_INVALID"
	def.RegularWindows = []SessionWindow{{OpenMinute: 0, CloseMinute: 720}, {OpenMinute: 600, CloseMinute: 900}}
	if err := reg.Register(def); err == nil {
		t.Fatal("overlapping sessions accepted")
	}
}
