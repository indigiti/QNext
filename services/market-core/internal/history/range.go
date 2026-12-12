package history

import (
	"errors"
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

func (s *Store) LoadRange(instrumentID, timeframe string, from, to time.Time) ([]domain.Bar, error) {
	if from.IsZero() || to.IsZero() {
		return nil, errors.New("from and to are required")
	}
	from = from.UTC()
	to = to.UTC()
	if !from.Before(to) {
		return nil, errors.New("from must be before to")
	}

	// UTC partitions always span 24 hours; no local DST arithmetic is needed.
	day := from.Truncate(24 * time.Hour)
	var result []domain.Bar
	for day.Before(to) {
		unlock, lockErr := retention.LockClosed(s.root, day, time.Now())
		if lockErr != nil {
			return nil, lockErr
		}
		var bars []domain.Bar
		var err error
		next := day.Add(24 * time.Hour)
		// Keep live/current-day reads off the closed-session cache path.
		if s.root == "" || instrumentID == "" || timeframe == "" {
			bars, err = s.loadDay(instrumentID, timeframe, day, false)
		} else if s.isCurrentDay(day) {
			bars, err = s.loadCurrentDay(instrumentID, timeframe, day)
		} else if cached, ok := s.closedRangeDay(instrumentID, timeframe, day); ok {
			bars = cached
		} else if indexed, ok := s.indexedSecondWindow(instrumentID, timeframe, day, from, to); ok {
			bars = indexed
		} else if from.After(day) || to.Before(next) {
			bars, err = s.loadDayDiskWindow(instrumentID, timeframe, day, from, to)
		} else {
			bars, err = s.loadDayDisk(instrumentID, timeframe, day)
		}
		unlock()
		if err != nil {
			return nil, err
		}
		// Both disk and current-day snapshots are ordered by open time.
		// Copy only the selected bars; callers cannot mutate the cache.
		start := sort.Search(len(bars), func(i int) bool {
			return !bars[i].OpenTime.Before(from)
		})
		end := sort.Search(len(bars), func(i int) bool {
			return !bars[i].OpenTime.Before(to)
		})
		result = append(result, bars[start:end]...)
		day = next
	}
	return result, nil
}
