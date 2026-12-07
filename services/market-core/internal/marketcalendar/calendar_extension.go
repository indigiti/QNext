package marketcalendar

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// CalendarYear is an operator-approved complete regular-session calendar
// for one exchange segment. Weekends remain closed; special sessions need
// their own explicit policy. No dates are inferred from another exchange.
type CalendarYear struct {
	CalendarID string    `json:"calendar_id"`
	Year       int       `json:"year"`
	Source     string    `json:"source"`
	Holidays   []Holiday `json:"holidays"`
}

type Holiday struct {
	Date string `json:"date"`
	Name string `json:"name"`
}

func validateCalendarYears(years []CalendarYear) error {
	if len(years) > 40 {
		return errors.New("too many calendar extensions")
	}
	next := map[string]int{"NSE_EQ": 2027, "NSE_FO": 2027, "BSE_EQ": 2027, "BSE_FO": 2027}
	for _, year := range years {
		if next[year.CalendarID] == 0 || year.Year != next[year.CalendarID] || year.Year > 2036 {
			return errors.New("calendar years must extend a known segment by one complete year")
		}
		if strings.TrimSpace(year.Source) == "" || len(year.Source) > 512 || len(year.Holidays) == 0 || len(year.Holidays) > 366 {
			return errors.New("calendar year requires official source and explicit holidays")
		}
		previous := ""
		for _, holiday := range year.Holidays {
			day, err := time.Parse("2006-01-02", holiday.Date)
			if err != nil || day.Format("2006-01-02") != holiday.Date || day.Year() != year.Year || holiday.Date <= previous ||
				strings.TrimSpace(holiday.Name) == "" || len(holiday.Name) > 256 {
				return errors.New("holidays must have unique ascending dates within the calendar year and names")
			}
			previous = holiday.Date
		}
		next[year.CalendarID]++
	}
	return nil
}

func copyCalendarYears(years []CalendarYear) []CalendarYear {
	result := append([]CalendarYear(nil), years...)
	for i := range result {
		result[i].Holidays = append([]Holiday(nil), years[i].Holidays...)
	}
	return result
}

// extendCalendar copies only when an actual extension exists. Registered
// definitions retain the built-in history; future years may be loaded later.
func extendCalendar(base Definition, policy *PolicyConfig) Definition {
	if policy == nil || base.Continuous {
		return base
	}
	copied := false
	for _, year := range policy.CalendarYears {
		if year.CalendarID != base.ID || base.SupportedTo != fmt.Sprintf("%04d-01-01", year.Year) {
			continue
		}
		if !copied {
			dates := make(map[string]string, len(base.ClosedDates)+len(year.Holidays))
			for date, name := range base.ClosedDates {
				dates[date] = name
			}
			base.ClosedDates = dates
			copied = true
		}
		for _, holiday := range year.Holidays {
			base.ClosedDates[holiday.Date] = holiday.Name
		}
		base.SupportedTo = fmt.Sprintf("%04d-01-01", year.Year+1)
		base.Version = policy.Version
	}
	return base
}

// EffectiveDefinition is used by watchdogs and administrative reporting
// outside the per-tick path, in addition to Registry.Definition.
func EffectiveDefinition(base Definition) Definition {
	return extendCalendar(base, activePolicy.Load())
}
