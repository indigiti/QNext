package main

import (
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
)

// evaluateMarketReadiness separates process liveness from ability to ingest
// and durably persist market data. During closed sessions provider freshness
// is irrelevant, but configuration, persistence and exchange calendar are not.
func evaluateMarketReadiness(
	now, started time.Time,
	liveConfigured, stopping bool,
	calendars *marketcalendar.Registry,
	latestProcessedMS int64,
	persistenceOK bool,
	persistenceReasons []string,
) (bool, []string) {
	var reasons []string
	if stopping {
		reasons = append(reasons, "shutting_down")
	}
	if !liveConfigured {
		reasons = append(reasons, "market_ingestion_not_configured")
	}
	if !persistenceOK {
		if len(persistenceReasons) == 0 {
			reasons = append(reasons, "history_persistence_unready")
		} else {
			reasons = append(reasons, persistenceReasons...)
		}
	}
	location, err := time.LoadLocation("Asia/Kolkata")
	if err != nil || calendars == nil {
		reasons = append(reasons, "calendar_unavailable")
	} else {
		local := now.In(location)
		start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
		end := start.AddDate(0, 0, 1)
		for _, id := range []string{"NSE_EQ", "BSE_EQ", "NSE_FO", "BSE_FO"} {
			if _, _, calendarErr := calendars.Windows(id, start, end, marketcalendar.SessionRegular); calendarErr != nil {
				reasons = append(reasons, "exchange_calendar_uncertified")
				break
			}
		}
	}
	// A reconnect can transiently prevent ticks. Do not replace /health
	// with /ready as a service restart probe.
	if liveConfigured && regularMarketSessionActive(now) && now.Sub(started) >= 90*time.Second {
		if latestProcessedMS <= 0 ||
			now.Sub(time.UnixMilli(latestProcessedMS)) > 90*time.Second {
			reasons = append(reasons, "market_feed_stale")
		}
	}
	return len(reasons) == 0, reasons
}

type calendarExpiryStatus struct {
	CalendarID     string `json:"calendar_id"`
	CertifiedUntil string `json:"certified_until"`
	DaysRemaining  int    `json:"days_remaining"`
	Status         string `json:"status"`
}

// The upper bound is exclusive. Warnings do not change readiness until the
// actual coverage expires and never invent holiday dates.
func calendarExpiryWarnings(now time.Time, calendars *marketcalendar.Registry, additional ...string) []calendarExpiryStatus {
	if calendars == nil {
		return nil
	}
	ids := []string{"NSE_EQ", "BSE_EQ", "NSE_FO", "BSE_FO"}
	seen := map[string]bool{"NSE_EQ": true, "BSE_EQ": true, "NSE_FO": true, "BSE_FO": true}
	extra := make([]string, 0, len(additional))
	for _, id := range additional {
		if id != "" && !seen[id] {
			seen[id] = true
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	ids = append(ids, extra...)
	result := make([]calendarExpiryStatus, 0, len(ids))
	for _, id := range ids {
		row := calendarExpiryStatus{CalendarID: id, Status: "UNKNOWN"}
		if definition, ok := calendars.Definition(id); ok {
			row.CertifiedUntil = definition.SupportedTo
			loc, err := time.LoadLocation(definition.Timezone)
			if err == nil {
				end, err := time.ParseInLocation("2006-01-02", definition.SupportedTo, loc)
				if err == nil {
					local := now.In(loc)
					today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
					// Civil dates, not elapsed hours: DST must not subtract a day.
					endDate := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
					todayDate := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
					row.DaysRemaining = int(endDate.Sub(todayDate).Hours() / 24)
					switch {
					case row.DaysRemaining <= 0:
						row.Status = "EXPIRED"
					case row.DaysRemaining <= 7:
						row.Status = "CRITICAL"
					case row.DaysRemaining <= 30:
						row.Status = "WARNING"
					case row.DaysRemaining <= 90:
						row.Status = "RENEWAL_DUE"
					default:
						row.Status = "CERTIFIED"
					}
				}
			}
		}
		result = append(result, row)
	}
	return result
}

// Direct-only installations use independent feed gates, not Indian session gates.
func evaluateConfiguredReadiness(now, started time.Time, indianConfigured, stopping bool, calendars *marketcalendar.Registry, latestProcessedMS int64, persistenceOK bool, persistenceReasons []string, targets []independentFeedTarget, processed func(string) int64) []string {
	var reasons []string
	if indianConfigured {
		_, reasons = evaluateMarketReadiness(now, started, true, stopping, calendars, latestProcessedMS, persistenceOK, persistenceReasons)
	} else {
		requested := false
		for _, target := range targets {
			requested = requested || target.Requested
		}
		if !requested {
			reasons = append(reasons, "market_ingestion_not_configured")
		}
		if stopping {
			reasons = append(reasons, "shutting_down")
		}
		if !persistenceOK {
			if len(persistenceReasons) == 0 {
				reasons = append(reasons, "history_persistence_unready")
			} else {
				reasons = append(reasons, persistenceReasons...)
			}
		}
	}
	return append(reasons, independentFeedReadiness(now, started, calendars, targets, processed)...)
}
