package main

import (
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
)

// independentFeedTarget describes a configured source without coupling readiness
// to a provider name, exchange-specific symbol, or a second candle engine.
type independentFeedTarget struct {
	ID         string
	CalendarID string
	Requested  bool
	Active     bool
}

func independentFeedReadiness(now, started time.Time, calendars *marketcalendar.Registry, targets []independentFeedTarget, processed func(string) int64) []string {
	var reasons []string
	for _, target := range targets {
		if !target.Requested {
			continue
		}
		if !target.Active {
			reasons = append(reasons, "feed_unavailable:"+target.ID)
			continue
		}
		if calendars == nil {
			reasons = append(reasons, "feed_calendar_uncertified:"+target.ID)
			continue
		}
		windows, _, err := calendars.Windows(target.CalendarID, now, now.Add(time.Nanosecond), marketcalendar.SessionRegular)
		if err != nil {
			reasons = append(reasons, "feed_calendar_uncertified:"+target.ID)
			continue
		}
		if len(windows) == 0 || now.Sub(started) < 90*time.Second {
			continue
		}
		at := processed(target.ID)
		if !processedFeedFresh(now, at) {
			reasons = append(reasons, "feed_stale:"+target.ID)
		}
	}
	return reasons
}

// Processing timestamps are local wall-clock evidence. A future watermark
// beyond the clock tolerance is not proof of current ingestion.
func processedFeedFresh(now time.Time, at int64) bool {
	if at <= 0 {
		return false
	}
	age := now.Sub(time.UnixMilli(at))
	return age >= -2*time.Second && age <= 90*time.Second
}
