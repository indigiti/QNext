package history

import (
	"errors"
	"math"
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// Calendar reconstruction is read-only and limited to explicitly bound,
// non-synthetic instruments. Stored provider and corrected bars always win.
// Daily buckets need complete physical minute coverage; longer periods
// need independently persisted daily finals for every certified session.
func (r *DerivedReader) RegisterCalendarInstruments(registry *marketcalendar.Registry, ids map[string]string) {
	r.calendars = registry
	r.calendarIDs = make(map[string]string)
	if registry == nil {
		return
	}
	for id, calendarID := range ids {
		_, ok := registry.Definition(calendarID)
		if id != "" && ok {
			r.calendarIDs[id] = calendarID
		}
	}
}

func calendarFrame(tf string) bool {
	switch tf {
	case "1D", "1W", "1M", "3M", "6M", "12M":
		return true
	default:
		return false
	}
}

func calendarBounds(at time.Time, tf string, loc *time.Location) (time.Time, time.Time) {
	local := at.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	switch tf {
	case "1D":
		return start, start.AddDate(0, 0, 1)
	case "1W":
		start = start.AddDate(0, 0, -((int(start.Weekday()) + 6) % 7))
		return start, start.AddDate(0, 0, 7)
	default:
		months := map[string]int{"1M": 1, "3M": 3, "6M": 6, "12M": 12}[tf]
		start = time.Date(local.Year(), time.Month((int(local.Month())-1)/months*months+1), 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(0, months, 0)
	}
}

func (r *DerivedReader) loadCalendarRange(id, target string, from, to time.Time) ([]domain.Bar, error) {
	stored, err := r.store.LoadRange(id, target, from, to)
	if err != nil || r.calendars == nil {
		return stored, err
	}
	def, ok := r.calendars.Definition(r.calendarIDs[id])
	if !ok {
		return stored, nil
	}
	loc, err := time.LoadLocation(def.Timezone)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	end := to
	if end.After(now) {
		end = now
	}
	if !from.Before(end) {
		return stored, nil
	}
	// Bound fallback work by both decoded bytes and bucket count. Larger
	// interactive histories use the newest-first paginated reader.
	seen := make(map[int64]bool, len(stored))
	for _, bar := range stored {
		seen[bar.OpenTime.UnixMilli()] = true
	}
	budget := int64(derivedMaxSourceBytes)
	var extra []domain.Bar
	attempted := false
	for cursor, attempts := end.Add(-time.Nanosecond), 0; attempts < 30 && !cursor.Before(from); attempts++ {
		open, closeAt := calendarBounds(cursor, target, loc)
		cursor = open.Add(-time.Nanosecond)
		if open.Before(from) || closeAt.After(now) || seen[open.UnixMilli()] ||
			open.Format("2006-01-02") < def.SupportedFrom || closeAt.Format("2006-01-02") > def.SupportedTo ||
			!r.targetAbsent(id, target, open.UTC().Truncate(24*time.Hour)) {
			continue
		}
		attempted = true
		bar, complete, err := r.reconstructCalendarBucket(id, target, def.ID, loc, open, closeAt, &budget)
		if err != nil {
			return nil, err
		}
		if complete {
			extra = append(extra, bar)
		}
		if budget <= 0 {
			break
		}
	}
	if !attempted {
		return stored, nil
	}
	// A provider or correction may have published the target during the
	// source scan. Re-read authority even when reconstruction was incomplete.
	stored, err = r.store.LoadRange(id, target, from, to)
	if err != nil {
		return nil, err
	}
	for _, bar := range extra {
		if r.targetAbsent(id, target, bar.OpenTime.UTC().Truncate(24*time.Hour)) {
			stored = append(stored, bar)
		}
	}
	sort.Slice(stored, func(i, j int) bool { return stored[i].OpenTime.Before(stored[j].OpenTime) })
	return stored, nil
}

func (r *DerivedReader) reconstructCalendarBucket(id, target, calendarID string, loc *time.Location, open, closeAt time.Time, budget *int64) (domain.Bar, bool, error) {
	windows, _, err := r.calendars.Windows(calendarID, open, closeAt, marketcalendar.SessionRegular)
	if err != nil || len(windows) == 0 || len(windows) > 8*366 {
		return domain.Bar{}, false, err
	}
	var children []domain.Bar
	// A split session may read the same UTC partition twice. A weekly or
	// monthly bucket reads multiple partitions. Reject mixed revisions.
	sources := make(map[string]derivedSourceIdentity)
	var lastDaily time.Time
	for _, window := range windows {
		tf, from, to := "1D", window.Start.In(loc), window.End.In(loc)
		if target == "1D" {
			tf, from, to = "1m", window.Start, window.End
		} else {
			from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)
			if from.Equal(lastDaily) {
				continue // split sessions share one authoritative daily bar
			}
			lastDaily = from
			to = from.AddDate(0, 0, 1)
		}
		bars, err := r.readCalendarSource(id, tf, from, to, budget, sources)
		if err != nil {
			return domain.Bar{}, false, err
		}
		if tf == "1D" {
			if len(bars) != 1 || !bars[0].OpenTime.Equal(from) || !bars[0].CloseTime.Equal(to) {
				return domain.Bar{}, false, nil
			}
		} else {
			if to.Sub(from)%time.Minute != 0 || len(bars) != int(to.Sub(from)/time.Minute) {
				return domain.Bar{}, false, nil
			}
			for i, bar := range bars {
				at := from.Add(time.Duration(i) * time.Minute)
				if !bar.OpenTime.Equal(at) || !bar.CloseTime.Equal(at.Add(time.Minute)) {
					return domain.Bar{}, false, nil
				}
			}
		}
		children = append(children, bars...)
	}
	if len(children) == 0 {
		return domain.Bar{}, false, nil
	}
	first, last := children[0], children[len(children)-1]
	result := domain.Bar{InstrumentID: id, Timeframe: target, OpenTime: open.UTC(), CloseTime: closeAt.UTC(),
		Open: first.Open, High: first.High, Low: first.Low, Close: last.Close, Final: true,
		AuthorityProvider: first.AuthorityProvider, Quality: first.Quality, Recovered: true,
		VolumeSource: first.VolumeSource, VolumeStatus: first.VolumeStatus, SourceSequence: last.SourceSequence,
		CandleEngineVersion: "calendar-reconstruction-v1"}
	for _, bar := range children {
		if bar.InstrumentID != id || !bar.Final || bar.AuthorityProvider == "" || bar.AuthorityProvider != first.AuthorityProvider ||
			bar.SyntheticVersion != "" || bar.SourceExpiry != "" || bar.VolumeSource != first.VolumeSource || bar.VolumeStatus != first.VolumeStatus ||
			bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered ||
			bar.Open <= 0 || bar.Close <= 0 || bar.Low <= 0 || bar.High < max(bar.Open, bar.Close) || bar.Low > min(bar.Open, bar.Close) || bar.Volume < 0 {
			return domain.Bar{}, false, nil
		}
		for _, value := range []float64{bar.Open, bar.High, bar.Low, bar.Close, bar.Volume} {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return domain.Bar{}, false, nil
			}
		}
		result.High = max(result.High, bar.High)
		result.Low = min(result.Low, bar.Low)
		result.Volume += bar.Volume
		if math.IsInf(result.Volume, 0) {
			return domain.Bar{}, false, nil
		}
		if domain.QualityRank(bar.Quality) > domain.QualityRank(result.Quality) {
			result.Quality = bar.Quality
		}
	}
	for path, before := range sources {
		after, stable := derivedSourceFiles(path)
		if !stable || !before.equal(after) {
			return domain.Bar{}, false, errDerivedSourceChanged
		}
	}
	return result, true, nil
}

func (r *DerivedReader) readCalendarSource(id, tf string, from, to time.Time, budget *int64, sources map[string]derivedSourceIdentity) ([]domain.Bar, error) {
	var result []domain.Bar
	end := to
	if tf == "1D" {
		end = from.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	}
	for day := from.UTC().Truncate(24 * time.Hour); day.Before(end); day = day.Add(24 * time.Hour) {
		path := r.store.dayPath(id, tf, day)
		before, ok := derivedSourceFiles(path)
		if !ok {
			// Missing physical source is incomplete, not an inferred session.
			return nil, nil
		}
		if *budget <= 0 {
			return nil, errors.New("calendar source read exceeds byte budget")
		}
		if previous, exists := sources[path]; exists && !previous.equal(before) {
			return nil, errDerivedSourceChanged
		}
		unlock, err := retention.LockClosed(r.store.root, day, time.Now())
		if err != nil {
			return nil, err
		}
		bars, err := r.store.loadDayDiskWindow(id, tf, day, from, to, budget)
		after, stable := derivedSourceFiles(path)
		unlock()
		if err != nil {
			return nil, err
		}
		if !stable || !before.equal(after) {
			return nil, errDerivedSourceChanged
		}
		sources[path] = after
		result = append(result, bars...)
	}
	return result, nil
}
