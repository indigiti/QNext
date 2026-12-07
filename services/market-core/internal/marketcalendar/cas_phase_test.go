package marketcalendar

import (
	"testing"
	"time"
)

func TestDecemberCashAuctionPhaseBoundaries(t *testing.T) {
	for _, tc := range []struct {
		clock string
		want  string
	}{
		{"15:29:59", "CONTINUOUS"},
		{"15:30:00", "CLOSING_AUCTION"},
		{"15:40:00", "CLOSING_AUCTION_MATCHING"},
		{"15:45:00", "TRANSITION"},
		{"15:50:00", "POST_CLOSE"},
		{"16:00:00", "OUTSIDE_SESSION"},
	} {
		at, _ := time.Parse(time.RFC3339, "2026-12-07T"+tc.clock+"+05:30")
		if got := CashClosingPhase(at); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.clock, got, tc.want)
		}
	}
}
