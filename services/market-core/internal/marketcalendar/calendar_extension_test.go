package marketcalendar

import (
	"testing"
	"time"
)

func TestCalendarExtensionKeepsSegmentHistoryIndependent(t *testing.T) {
	year := CalendarYear{
		CalendarID: "NSE_FO", Year: 2027, Source: "synthetic test notice",
		Holidays: []Holiday{{Date: "2027-01-26", Name: "test closure"}},
	}
	policy := PolicyConfig{Version: "fixture", CalendarYears: []CalendarYear{year}}
	if err := ValidatePolicy(policy); err != nil {
		t.Fatal(err)
	}
	base := NSEDerivatives2026()
	extended := extendCalendar(base, &policy)
	if extended.SupportedTo != "2028-01-01" || extended.ClosedDates["2027-01-26"] != "test closure" ||
		extended.ClosedDates["2026-12-25"] == "" {
		t.Fatalf("incorrect extension: %+v", extended)
	}
	if base.SupportedTo != "2027-01-01" || base.ClosedDates["2027-01-26"] != "" {
		t.Fatal("extension mutated historical base calendar")
	}
	if got := extendCalendar(BSEDerivatives2026(), &policy); got.SupportedTo != "2027-01-01" {
		t.Fatal("NSE holiday extension leaked into BSE")
	}
	now := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	if err := ValidatePolicyAppend(nil, policy, now); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePolicyAppend(nil, policy, now.AddDate(1, 0, 0)); err == nil {
		t.Fatal("accepted already-started calendar year")
	}
	next := PolicyConfig{Version: "next", CalendarYears: copyCalendarYears(policy.CalendarYears)}
	next.CalendarYears[0].Holidays[0].Name = "edited"
	next.CalendarYears = append(next.CalendarYears, CalendarYear{
		CalendarID: "NSE_FO", Year: 2028, Source: "test notice",
		Holidays: []Holiday{{Date: "2028-01-26", Name: "fixture"}},
	})
	if err := ValidatePolicyAppend(&policy, next, now); err == nil {
		t.Fatal("accepted rewrite of installed holiday calendar")
	}
}

func TestRejectIncompleteCalendarSequence(t *testing.T) {
	for _, year := range []CalendarYear{
		{CalendarID: "NSE_FO", Year: 2028, Source: "fixture", Holidays: []Holiday{{Date: "2028-01-26", Name: "test"}}},
		{CalendarID: "NSE_FO", Year: 2027, Source: "fixture"},
		{CalendarID: "NSE_FO", Year: 2027, Source: "fixture", Holidays: []Holiday{{Date: "2026-01-26", Name: "test"}}},
		{CalendarID: "NSE_FO", Year: 2027, Source: "fixture", Holidays: []Holiday{{Date: "2027-01-26", Name: "test"}, {Date: "2027-01-26", Name: "duplicate"}}},
	} {
		if err := ValidatePolicy(PolicyConfig{Version: "fixture", CalendarYears: []CalendarYear{year}}); err == nil {
			t.Fatalf("accepted invalid extension: %+v", year)
		}
	}
}

func TestCalendarWindowsUseOnePolicySnapshot(t *testing.T) {
	reg := DefaultRegistry()
	policy := PolicyConfig{
		Version: "snapshot-fixture",
		Rules: []SessionRule{
			{EffectiveFrom: "2027-01-04", DerivativeClose: 52, Source: "fixture notice"},
		},
		CalendarYears: []CalendarYear{{
			CalendarID: "NSE_FO", Year: 2027, Source: "fixture notice",
			Holidays: []Holiday{{Date: "2027-01-05", Name: "fixture holiday"}},
		}},
	}
	if err := ValidatePolicy(policy); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, equityIST)
	to := from.AddDate(0, 0, 3)
	windows, def, err := reg.windowsWithPolicy("NSE_FO", from, to, SessionRegular, &policy)
	if err != nil {
		t.Fatal(err)
	}
	if def.Version != policy.Version || len(windows) != 2 {
		t.Fatalf("snapshot definition and holidays differ: %s %+v", def.Version, windows)
	}
	for _, window := range windows {
		closeAt := window.End.In(equityIST)
		if closeAt.Hour() != 15 || closeAt.Minute() != 52 || closeAt.Day() == 5 {
			t.Fatalf("snapshot close mismatch: %v", closeAt)
		}
	}
	if _, _, err := reg.windowsWithPolicy("NSE_FO", from, to, SessionRegular, nil); err == nil {
		t.Fatal("old snapshot unexpectedly admitted uncertified 2027 dates")
	}
}
