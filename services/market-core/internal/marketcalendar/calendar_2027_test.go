package marketcalendar

import (
	"testing"
	"time"
)

func TestDefault2027RegularCalendar(t *testing.T) {
	policy := Default2027Policy()
	if err := ValidatePolicy(policy); err != nil {
		t.Fatal(err)
	}
	reg := DefaultRegistry()
	for _, id := range []string{"NSE_EQ", "NSE_FO", "BSE_EQ", "BSE_FO"} {
		for _, tc := range []struct {
			month time.Month
			day   int
			open  bool
		}{
			{time.January, 1, true},
			{time.January, 2, false},
			{time.January, 26, false},
			{time.October, 29, false},
			{time.December, 31, true},
		} {
			from := time.Date(2027, tc.month, tc.day, 0, 0, 0, 0, equityIST)
			windows, def, err := reg.windowsWithPolicy(id, from, from.AddDate(0, 0, 1), SessionRegular, &policy)
			if err != nil || (len(windows) > 0) != tc.open || def.SupportedTo != "2028-01-01" {
				t.Fatalf("%s %s: windows=%v definition=%s err=%v", id, from, windows, def.SupportedTo, err)
			}
		}
	}
}
