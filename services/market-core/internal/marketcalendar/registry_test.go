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
