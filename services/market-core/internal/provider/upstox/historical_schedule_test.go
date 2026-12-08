package upstox

import (
	"testing"
	"time"
)

func TestNextDailyRepair(t *testing.T) {
	ist := time.FixedZone("IST", 19800)
	for _, tc := range []struct {
		now, want time.Time
	}{
		{time.Date(2026, 12, 8, 16, 0, 0, 0, ist), time.Date(2026, 12, 8, 17, 15, 0, 0, ist)},
		{time.Date(2026, 12, 8, 17, 15, 0, 0, ist), time.Date(2026, 12, 9, 17, 15, 0, 0, ist)},
		{time.Date(2026, 12, 11, 18, 0, 0, 0, ist), time.Date(2026, 12, 14, 17, 15, 0, 0, ist)},
		{time.Date(2026, 12, 12, 10, 0, 0, 0, ist), time.Date(2026, 12, 14, 17, 15, 0, 0, ist)},
	} {
		if got := NextDailyRepair(tc.now); !got.Equal(tc.want) {
			t.Fatalf("next repair after %v: got %v want %v", tc.now, got, tc.want)
		}
	}
}
