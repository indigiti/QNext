package marketcalendar

import "time"

var equityIST = time.FixedZone("IST", 19800)

// EquityDerivativeCloseMinute returns the segment-level close at 15:xx IST.
func EquityDerivativeCloseMinute(at time.Time) int {
	day := at.In(equityIST).Format("2006-01-02")
	switch {
	case day < "2026-08-03":
		return 30
	case day < "2026-12-07":
		return 40
	default:
		return 45
	}
}

// IndexExpiryClosed identifies the revised expiry-day cutoff for index F&O.
// Do not use this for stock derivatives.
func IndexExpiryClosed(at time.Time, expiry string) bool {
	if at.IsZero() || expiry == "" {
		return false
	}
	local := at.In(equityIST)
	day := local.Format("2006-01-02")
	return day >= "2026-12-07" && expiry == day &&
		local.Hour()*60+local.Minute() >= 15*60+30
}
