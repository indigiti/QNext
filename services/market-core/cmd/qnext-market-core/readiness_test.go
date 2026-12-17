package main

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
)

func TestReadinessChecksIngestionPersistenceCalendarAndSession(t *testing.T) {
	ist, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	cal := marketcalendar.DefaultRegistry()
	day := time.Date(2026, 11, 23, 10, 30, 0, 0, ist)
	check := func(now, started time.Time, configured, stopping bool, recent int64, storageOK bool, storageReasons []string) (bool, []string) {
		return evaluateMarketReadiness(now, started, configured, stopping, cal, recent, storageOK, storageReasons)
	}
	if ok, reasons := check(day, day.Add(-3*time.Minute), true, false, day.Add(-time.Second).UnixMilli(), true, nil); !ok {
		t.Fatalf("healthy live session unready: %v", reasons)
	}
	if ok, _ := check(day, day.Add(-3*time.Minute), false, false, 0, true, nil); ok {
		t.Fatal("unconfigured market accepted")
	}
	if ok, _ := check(day, day.Add(-3*time.Minute), true, false, 0, true, nil); ok {
		t.Fatal("missing live ticks accepted")
	}
	if ok, _ := check(day, day.Add(-3*time.Minute), true, false, day.Add(-2*time.Minute).UnixMilli(), true, nil); ok {
		t.Fatal("stale ticks accepted")
	}
	if ok, _ := check(day, day.Add(-30*time.Second), true, false, 0, true, nil); !ok {
		t.Fatal("startup grace period should prevent premature stale readiness")
	}
	if ok, _ := check(day, day.Add(-3*time.Minute), true, false, day.UnixMilli(), false, []string{"history_persistence_error"}); ok {
		t.Fatal("disk errors accepted")
	}
	if ok, _ := check(day, day.Add(-3*time.Minute), true, true, day.UnixMilli(), true, nil); ok {
		t.Fatal("shutdown accepted")
	}

	afterClose := time.Date(2026, 11, 23, 17, 0, 0, 0, ist)
	if ok, reasons := check(afterClose, day, true, false, 0, true, nil); !ok {
		t.Fatalf("closed market incorrectly requires ticks: %v", reasons)
	}

	uncertified := time.Date(2027, 1, 4, 10, 30, 0, 0, ist)
	if ok, reasons := check(uncertified, uncertified.Add(-2*time.Minute), true, false, uncertified.UnixMilli(), true, nil); ok {
		t.Fatalf("2027 uncertified calendar allowed: %v", reasons)
	}
}

func TestCalendarExpiryWarnings(t *testing.T) {
	ist, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	cal := marketcalendar.DefaultRegistry()
	for _, tc := range []struct {
		day    time.Time
		status string
		days   int
	}{
		{time.Date(2026, 9, 1, 12, 0, 0, 0, ist), "CERTIFIED", 122},
		{time.Date(2026, 11, 1, 12, 0, 0, 0, ist), "RENEWAL_DUE", 61},
		{time.Date(2026, 12, 14, 12, 0, 0, 0, ist), "WARNING", 18},
		{time.Date(2026, 12, 31, 12, 0, 0, 0, ist), "CRITICAL", 1},
		{time.Date(2027, 1, 1, 12, 0, 0, 0, ist), "EXPIRED", 0},
	} {
		rows := calendarExpiryWarnings(tc.day, cal)
		if len(rows) != 4 {
			t.Fatalf("expected four exchange segments, got %d", len(rows))
		}
		for _, row := range rows {
			if row.Status != tc.status || row.DaysRemaining != tc.days {
				t.Fatalf("unexpected calendar expiry: %+v on %v", row, tc.day)
			}
		}
	}
}

func TestDirectOnlyReadinessIndependentOfIndianCalendar(t *testing.T) {
	now := time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)
	cal := marketcalendar.DefaultRegistry()
	targets := []independentFeedTarget{{ID: "OKX:XAU-USDT-SWAP", CalendarID: "OKX_CRYPTO_24_7", Requested: true, Active: true}}
	check := func(at int64, storageOK bool) []string {
		return evaluateConfiguredReadiness(now, now.Add(-3*time.Minute), false, false, cal, 0, storageOK, nil, targets, func(string) int64 { return at })
	}
	if reasons := check(now.UnixMilli(), true); len(reasons) != 0 {
		t.Fatalf("direct-only readiness blocked: %v", reasons)
	}
	if reasons := check(0, true); len(reasons) == 0 {
		t.Fatal("stale direct feed accepted")
	}
	if reasons := check(now.UnixMilli(), false); len(reasons) == 0 {
		t.Fatal("unready persistence accepted")
	}
	rows := calendarExpiryWarnings(now, cal, "OKX_CRYPTO_24_7", "OKX_CRYPTO_24_7")
	if len(rows) != 5 || rows[4].CalendarID != "OKX_CRYPTO_24_7" || rows[4].Status == "UNKNOWN" {
		t.Fatalf("direct calendar missing: %+v", rows)
	}
}
