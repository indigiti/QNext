package history

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type diskFingerprint struct {
	exists    bool
	size      int64
	modTimeNS int64
}

func (f diskFingerprint) equal(other diskFingerprint) bool {
	return f.exists == other.exists && f.size == other.size && f.modTimeNS == other.modTimeNS
}

type cachedSeries struct {
	loaded  bool
	bars    map[string]domain.Bar
	disk    diskFingerprint
	ordered []domain.Bar // immutable after publication
	pending []domain.Bar // bounded chronological suffix since the last snapshot
	pins    int
	touched uint64
}

type currentDayCache struct {
	mu        sync.Mutex
	loadLocks [16]sync.Mutex
	now       func() time.Time
	activeDay string
	series    map[string]*cachedSeries
	maxBars   int
	maxSeries int
	resident  int
	clock     uint64
	evictions uint64

	hits               atomic.Uint64
	misses             atomic.Uint64
	diskLoads          atomic.Uint64
	externalRefreshes  atomic.Uint64
	lastDiskLoadAtMS   atomic.Int64
	lastDiskLoadTimeMS atomic.Int64
}

type CacheStats struct {
	Day                    string `json:"day,omitempty"`
	Streams                int    `json:"streams"`
	Bars                   int    `json:"bars"`
	MaxBars                int    `json:"max_bars,omitempty"`
	MaxSeries              int    `json:"max_series,omitempty"`
	Evictions              uint64 `json:"evictions"`
	PinnedSeries           int    `json:"pinned_series"`
	PinnedBars             int    `json:"pinned_bars"`
	BudgetExceeded         bool   `json:"budget_exceeded"`
	Hits                   uint64 `json:"hits"`
	Misses                 uint64 `json:"misses"`
	DiskLoads              uint64 `json:"disk_loads"`
	ExternalRefreshes      uint64 `json:"external_refreshes"`
	LastDiskLoadAtMS       int64  `json:"last_disk_load_at_ms,omitempty"`
	LastDiskLoadDurationMS int64  `json:"last_disk_load_duration_ms,omitempty"`
}

func newCurrentDayCache() *currentDayCache {
	return &currentDayCache{
		now:    func() time.Time { return time.Now().UTC() },
		series: make(map[string]*cachedSeries),
	}
}

func (s *Store) isCurrentDay(day time.Time) bool {
	if s == nil || s.cache == nil || day.IsZero() {
		return false
	}
	return utcDayNumber(s.cache.now()) == utcDayNumber(day)
}

// Unix seconds give the UTC partition number without repeated calendar
// decomposition on every warm read. Floor negative epochs as well.
func utcDayNumber(at time.Time) int64 {
	sec := at.Unix()
	day := sec / 86400
	if sec < 0 && sec%86400 != 0 {
		day--
	}
	return day
}

// Configure before any producer or reader starts. This is a resident-cache
// budget, not a process RSS cap. In-flight durable writes and hydration are
// pinned and may temporarily exceed it rather than lose accepted candles.
func (s *Store) EnableCurrentDayCacheBudget(maxBars, maxSeries int) {
	if maxBars > 0 && maxSeries > 0 {
		s.cache.maxBars, s.cache.maxSeries = maxBars, maxSeries
	}
}

func (c *currentDayCache) touch(series *cachedSeries) {
	c.clock++
	series.touched = c.clock
}

func (c *currentDayCache) merge(series *cachedSeries, bar domain.Bar) {
	before := len(series.bars)
	series.merge(bar)
	c.resident += len(series.bars) - before
	c.touch(series)
}

func (c *currentDayCache) trim() {
	if c.maxBars == 0 {
		return
	}
	for c.resident > c.maxBars || len(c.series) > c.maxSeries {
		var oldest *cachedSeries
		var victim string
		for key, series := range c.series {
			if series.pins == 0 && (oldest == nil || series.touched < oldest.touched) {
				victim, oldest = key, series
			}
		}
		if oldest == nil {
			return
		}
		c.resident -= len(oldest.bars)
		delete(c.series, victim)
		c.evictions++
	}
}

func (s *Store) observeBar(bar domain.Bar) {
	s.observeBarWithPin(bar, false)
}

func (s *Store) observeBarWithPin(bar domain.Bar, pin bool) {
	if s == nil || s.cache == nil || !bar.Final || !s.isCurrentDay(bar.OpenTime) {
		return
	}
	day := bar.OpenTime.UTC().Format("2006-01-02")
	key := cacheSeriesKey(bar.InstrumentID, bar.Timeframe)

	s.cache.mu.Lock()
	if !s.isCurrentDay(bar.OpenTime) || !s.cache.ensureDayLocked(day) {
		s.cache.mu.Unlock()
		return
	}
	series := s.cache.series[key]
	if series == nil {
		series = &cachedSeries{bars: make(map[string]domain.Bar)}
		s.cache.series[key] = series
	}
	if pin {
		series.pins++
	}
	s.cache.merge(series, bar)
	s.cache.trim()
	s.cache.mu.Unlock()
}

// A queued final can be evicted only after durable persistence or an
// explicitly authorized expiry. Never evict while hydration is merging.
func (s *Store) releaseQueuedBar(bar domain.Bar) {
	if s.cache.maxBars == 0 || s.omissionCandidate(bar) {
		return
	}
	c := s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeDay != bar.OpenTime.UTC().Format("2006-01-02") {
		return
	}
	if series := c.series[cacheSeriesKey(bar.InstrumentID, bar.Timeframe)]; series != nil && series.pins > 0 {
		series.pins--
	}
	c.trim()
}

// Bound the number of hydration locks while allowing unrelated series to
// load in parallel. The cache mutex still protects immutable snapshots.
func (c *currentDayCache) loadLock(key string) *sync.Mutex {
	hash := uint32(2166136261)
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= 16777619
	}
	return &c.loadLocks[hash%uint32(len(c.loadLocks))]
}

func (s *Store) loadCurrentDay(instrumentID, timeframe string, day time.Time, budget ...*int64) ([]domain.Bar, error) {
	// A dependency reference is authoritative even if a cache was hydrated
	// before its publication. Read it and its physical correction overlay.
	if _, supported := liveDependencySource(timeframe); supported {
		if _, err := os.Lstat(s.dayPath(instrumentID, timeframe, day) + ".ref"); !os.IsNotExist(err) {
			return s.loadDayDisk(instrumentID, timeframe, day, budget...)
		}
	}
	dayKey := day.UTC().Format("2006-01-02")
	seriesKey := cacheSeriesKey(instrumentID, timeframe)
	bars, loaded, fresh, err := s.cachedBarsFresh(dayKey, seriesKey, instrumentID, timeframe, day)
	if err != nil {
		return nil, err
	}
	if loaded && fresh {
		s.cache.hits.Add(1)
		return bars, nil
	}
	if !s.isCurrentDay(day) {
		return s.loadDayDisk(instrumentID, timeframe, day, budget...)
	}
	s.cache.misses.Add(1)

	// Same-series hydration remains single-flight; unrelated stripes do
	// not wait for a slow disk scan of another market.
	lock := s.cache.loadLock(seriesKey)
	lock.Lock()
	defer lock.Unlock()
	bars, loaded, fresh, err = s.cachedBarsFresh(dayKey, seriesKey, instrumentID, timeframe, day)
	if err != nil {
		return nil, err
	}
	if loaded && fresh {
		return bars, nil
	}
	if loaded && externallyWrittenSeries(instrumentID) {
		// NIFTY-SYN+ is persisted by qnext-data-collector while Market Core
		// serves history from a different process. Count only actual refreshes
		// after acquiring the single-loader lock, not all concurrent waiters.
		s.cache.externalRefreshes.Add(1)
	}

	// Pin a hydration slot before disk access; concurrent writes must
	// merge into the same resident series until the snapshot is published.
	if s.cache.maxBars > 0 {
		s.cache.mu.Lock()
		if !s.isCurrentDay(day) || !s.cache.ensureDayLocked(dayKey) {
			s.cache.mu.Unlock()
			return s.loadDayDisk(instrumentID, timeframe, day, budget...)
		}
		series := s.cache.series[seriesKey]
		if series == nil {
			series = &cachedSeries{bars: make(map[string]domain.Bar)}
			s.cache.series[seriesKey] = series
		}
		series.pins++
		s.cache.trim()
		s.cache.mu.Unlock()
		defer func() {
			s.cache.mu.Lock()
			if s.cache.activeDay == dayKey && s.cache.series[seriesKey] == series {
				series.pins--
				s.cache.trim()
			}
			s.cache.mu.Unlock()
		}()
	}
	started := time.Now()
	// Capture the file fingerprint before scanning. If another process appends
	// while the scan is in progress, the next request will see a newer size or
	// mtime and refresh again rather than incorrectly marking the cache fresh.
	fingerprint, err := s.dayFingerprint(instrumentID, timeframe, day)
	if err != nil {
		return nil, err
	}
	diskBars, err := s.loadDayDisk(instrumentID, timeframe, day, budget...)
	if err != nil {
		return nil, err
	}
	loadedAt := time.Now().UTC()

	s.cache.mu.Lock()
	// A slow scan begun before midnight cannot replace the new day's
	// resident series or its accepted-but-not-yet-durable finals.
	if !s.isCurrentDay(day) || !s.cache.ensureDayLocked(dayKey) {
		s.cache.mu.Unlock()
		return diskBars, nil
	}
	series := s.cache.series[seriesKey]
	if series == nil {
		series = &cachedSeries{bars: make(map[string]domain.Bar)}
		s.cache.series[seriesKey] = series
	}
	for _, bar := range diskBars {
		s.cache.merge(series, bar)
	}
	series.loaded = true
	series.disk = fingerprint
	bars = series.snapshot()
	s.cache.mu.Unlock()

	s.cache.diskLoads.Add(1)
	s.cache.lastDiskLoadAtMS.Store(loadedAt.UnixMilli())
	s.cache.lastDiskLoadTimeMS.Store(time.Since(started).Milliseconds())
	return bars, nil
}

func (s *Store) cachedBarsFresh(
	day string,
	key string,
	instrumentID string,
	timeframe string,
	at time.Time,
) ([]domain.Bar, bool, bool, error) {
	s.cache.mu.Lock()
	if !s.isCurrentDay(at) || !s.cache.ensureDayLocked(day) {
		s.cache.mu.Unlock()
		return nil, false, false, nil
	}
	series := s.cache.series[key]
	if series == nil || !series.loaded {
		s.cache.mu.Unlock()
		return nil, false, false, nil
	}
	s.cache.touch(series)
	// RAM-owned series can publish their immutable snapshot under the
	// lock already held. SYN+ remains subject to external disk freshness.
	if !externallyWrittenSeries(instrumentID) {
		bars := series.snapshot()
		s.cache.mu.Unlock()
		return bars, true, true, nil
	}
	knownDisk := series.disk
	s.cache.mu.Unlock()

	currentDisk, err := s.dayFingerprint(instrumentID, timeframe, at)
	if err != nil {
		return nil, true, false, err
	}
	if !knownDisk.equal(currentDisk) {
		return nil, true, false, nil
	}

	bars, ok := s.cachedBars(day, key)
	return bars, ok, ok, nil
}

func externallyWrittenSeries(instrumentID string) bool {
	return strings.HasSuffix(strings.ToUpper(strings.TrimSpace(instrumentID)), "-SYN+")
}

func (s *Store) dayFingerprint(instrumentID, timeframe string, at time.Time) (diskFingerprint, error) {
	info, err := os.Stat(s.dayPath(instrumentID, timeframe, at))
	if os.IsNotExist(err) {
		return diskFingerprint{}, nil
	}
	if err != nil {
		return diskFingerprint{}, err
	}
	return diskFingerprint{
		exists:    true,
		size:      info.Size(),
		modTimeNS: info.ModTime().UnixNano(),
	}, nil
}

// refreshDiskFingerprint is called after this Store's asynchronous writer has
// durably appended a final. It primarily benefits SYN+ when the collector ever
// reads its own chart cache; ordinary Market Core Index/SYN series stay RAM-led.
func (s *Store) refreshDiskFingerprint(bar domain.Bar) {
	// Only externally written series consult disk fingerprints on warm reads.
	// Avoid a filesystem stat and a cache lock on every locally owned final.
	if s == nil || s.cache == nil || !bar.Final || !externallyWrittenSeries(bar.InstrumentID) || !s.isCurrentDay(bar.OpenTime) {
		return
	}
	fingerprint, err := s.dayFingerprint(bar.InstrumentID, bar.Timeframe, bar.OpenTime)
	if err != nil {
		return
	}
	day := bar.OpenTime.UTC().Format("2006-01-02")
	key := cacheSeriesKey(bar.InstrumentID, bar.Timeframe)
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if !s.isCurrentDay(bar.OpenTime) || !s.cache.ensureDayLocked(day) {
		return
	}
	if series := s.cache.series[key]; series != nil {
		series.disk = fingerprint
	}
}

func (s *Store) cachedBars(day, key string) ([]domain.Bar, bool) {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if day != s.cache.activeDay {
		return nil, false
	}
	series := s.cache.series[key]
	if series == nil || !series.loaded {
		return nil, false
	}
	s.cache.touch(series)
	return series.snapshot(), true
}

func (c *currentDayCache) ensureDayLocked(day string) bool {
	if c.activeDay == day {
		return true
	}
	// UTC ISO dates sort chronologically. Never rewind the live cache.
	if day < c.activeDay {
		return false
	}
	c.activeDay = day
	c.resident = 0
	c.series = make(map[string]*cachedSeries)
	return true
}

// Caller holds cache.mu. Keep the same latest-revision rules as disk hydration.
func (s *cachedSeries) merge(bar domain.Bar) {
	key := bar.Key()
	previous, exists := s.bars[key]
	if exists && (bar.Revision < previous.Revision || bar == previous) {
		return
	}
	s.bars[key] = bar
	if s.ordered != nil && !exists && len(s.pending) < 256 {
		// Fast path for ordinary final candles. Keep the published slice
		// immutable and delay materializing its new suffix until a read.
		if len(s.pending) > 0 {
			if s.pending[len(s.pending)-1].OpenTime.Before(bar.OpenTime) {
				s.pending = append(s.pending, bar)
				return
			}
		} else if len(s.ordered) == 0 || s.ordered[len(s.ordered)-1].OpenTime.Before(bar.OpenTime) {
			s.pending = append(s.pending, bar)
			return
		}
	}
	// Corrections, out-of-order arrivals and large batches take the
	// original full rebuild path.
	s.ordered = nil
	s.pending = nil
}

// Caller holds cache.mu. Never mutate a published snapshot: range readers may
// still hold it after the lock is released, including during day rollover.
func (s *cachedSeries) snapshot() []domain.Bar {
	if s.ordered == nil {
		s.ordered = sortedBars(s.bars)
	} else if len(s.pending) > 0 {
		next := make([]domain.Bar, len(s.ordered)+len(s.pending))
		n := copy(next, s.ordered)
		copy(next[n:], s.pending)
		s.ordered = next
	}
	s.pending = nil
	return s.ordered
}

func cacheSeriesKey(instrumentID, timeframe string) string {
	return instrumentID + "\x00" + timeframe
}

func (s *Store) CacheStats() CacheStats {
	if s == nil || s.cache == nil {
		return CacheStats{}
	}
	s.cache.mu.Lock()
	stats := CacheStats{Day: s.cache.activeDay, Streams: len(s.cache.series),
		MaxBars: s.cache.maxBars, MaxSeries: s.cache.maxSeries, Evictions: s.cache.evictions}
	stats.Bars = s.cache.resident
	for _, series := range s.cache.series {
		if series.pins > 0 {
			stats.PinnedSeries++
			stats.PinnedBars += len(series.bars)
		}
	}
	stats.BudgetExceeded = s.cache.maxBars > 0 && (stats.Bars > s.cache.maxBars || stats.Streams > s.cache.maxSeries)
	s.cache.mu.Unlock()
	stats.Hits = s.cache.hits.Load()
	stats.Misses = s.cache.misses.Load()
	stats.DiskLoads = s.cache.diskLoads.Load()
	stats.ExternalRefreshes = s.cache.externalRefreshes.Load()
	stats.LastDiskLoadAtMS = s.cache.lastDiskLoadAtMS.Load()
	stats.LastDiskLoadDurationMS = s.cache.lastDiskLoadTimeMS.Load()
	return stats
}
