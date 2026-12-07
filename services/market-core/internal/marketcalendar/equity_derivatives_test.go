package marketcalendar

import (
	"testing"
	"time"
)

func TestDecember2026DerivativeRegimes(t *testing.T) {
	for _, tc := range []struct {
		day  string
		want int
	}{
		{"2026-07-31", 30},
		{"2026-08-03", 40},
		{"2026-12-04", 40},
		{"2026-12-07", 45},
	} {
		at, _ := time.Parse(time.RFC3339, tc.day+"T15:20:00+05:30")
		for _, id := range []string{"NSE_FO", "BSE_FO", "NSE_EQ", "BSE_EQ"} {
			want := tc.want
			if id == "NSE_EQ" || id == "BSE_EQ" {
				want = 30
			}
			windows, _, err := DefaultRegistry().Windows(id, at, at.Add(time.Hour), SessionRegular)
			if err != nil || len(windows) != 1 || windows[0].End.In(equityIST).Minute() != want {
				t.Fatalf("%s %s: windows=%v err=%v want close 15:%d", id, tc.day, windows, err, want)
			}
		}
	}
}

func TestDecemberIndexExpiryCutoff(t *testing.T) {
	for _, tc := range []struct {
		at     string
		expiry string
		want   bool
	}{
		{"2026-12-04T15:40:00+05:30", "2026-12-04", false},
		{"2026-12-08T15:29:59+05:30", "2026-12-08", false},
		{"2026-12-08T15:30:00+05:30", "2026-12-08", true},
		{"2026-12-08T15:44:59+05:30", "2026-12-15", false},
	} {
		at, _ := time.Parse(time.RFC3339, tc.at)
		if got := IndexExpiryClosed(at, tc.expiry); got != tc.want {
			t.Errorf("%s expiry=%s: got %v want %v", tc.at, tc.expiry, got, tc.want)
		}
	}
}
