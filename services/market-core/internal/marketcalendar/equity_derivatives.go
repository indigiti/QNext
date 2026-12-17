package marketcalendar

import "time"

var equityIST = time.FixedZone("IST", 19800)

// EquityDerivativeCloseMinute returns the segment-level close at 15:xx IST.
func EquityDerivativeCloseMinute(at time.Time) int {
	return equityDerivativeCloseMinuteWithPolicy(at, activePolicy.Load())
}

func equityDerivativeCloseMinuteWithPolicy(at time.Time, policy *PolicyConfig) int {
	day := at.In(equityIST).Format("2006-01-02")
	if minute, ok := configuredDerivativeClose(policy, day); ok {
		return minute
	}
	switch {
	case day < "2026-08-03":
		return 30
	case day < "2026-12-07":
		return 40
	default:
		return 45
	}
}

// IndexExpiryCloseMinute resolves the separately configured index expiry
// cutoff, with the original December regime as the compatibility default.
func IndexExpiryCloseMinute(at time.Time) int {
	if rule, ok := configuredRule(activePolicy.Load(), at.In(equityIST).Format("2006-01-02")); ok && rule.ExpiryClose != 0 {
		return rule.ExpiryClose
	}
	return 30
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
		local.Hour()*60+local.Minute() >= 15*60+IndexExpiryCloseMinute(at)
}

// RegularCloseOn resolves the date-versioned close without modifying the
// published segment definition or reinterpreting existing history.
func (d Definition) RegularCloseOn(at time.Time) Clock {
	if d.ID == "NSE_FO" || d.ID == "BSE_FO" {
		return Clock{Hour: 15, Minute: EquityDerivativeCloseMinute(at)}
	}
	return d.RegularClose
}

// CashClosingPhase is deliberately separate from continuous chart candles.
// It is a time classification, not an assertion that a broker tick is an
// official auction or settlement price.
func CashClosingPhase(at time.Time) string {
	local := at.In(equityIST)
	minute := local.Hour()*60 + local.Minute()
	if local.Format("2006-01-02") < "2026-12-07" {
		return "LEGACY"
	}
	switch {
	case minute >= 9*60+15 && minute < 15*60+30:
		return "CONTINUOUS"
	case minute >= 15*60+30 && minute < 15*60+40:
		return "CLOSING_AUCTION"
	case minute >= 15*60+40 && minute < 15*60+45:
		return "CLOSING_AUCTION_MATCHING"
	case minute >= 15*60+45 && minute < 15*60+50:
		return "TRANSITION"
	case minute >= 15*60+50 && minute < 16*60:
		return "POST_CLOSE"
	default:
		return "OUTSIDE_SESSION"
	}
}
