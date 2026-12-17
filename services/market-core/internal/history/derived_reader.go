package history

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

const (
	derivedMaxDays        = 30
	derivedMaxEntries     = 16
	derivedMaxCachedBars  = 32768
	derivedMaxSourceBytes = 32 * 1024 * 1024
	derivedCacheTTL       = time.Minute
)

type derivedDayKey struct {
	id, timeframe, day string
	current            bool
	calendar           string
}

type derivedDay struct {
	info derivedSourceIdentity
	bars []domain.Bar
	at   time.Time
}

// One shared immutable closed-day source snapshot per reader. Keeping only
// the most recent lane avoids multiplying memory by the number of targets.
type derivedSourceSnapshot struct {
	key  derivedDayKey
	info derivedSourceIdentity
	bars []domain.Bar
	at   time.Time
}

// Result fields are published before closing done. Waiters can distinguish
// an empty successful reconstruction from a failed or timed-out builder.
type derivedBuild struct {
	key  derivedDayKey
	done chan struct{}
	info derivedSourceIdentity
	bars []domain.Bar
	err  error
}

var errDerivedSourceChanged = errors.New("canonical source changed during reconstruction")

type HistoricalSourceResolver func(string) (string, bool)

type HistoricalReconstructor func(string, string, []domain.Bar, *candle.Engine) ([]domain.Bar, int, error)

// DerivedReader is an optional chart-only read adapter. It never replaces
// persisted bars, repairs sources or writes history. Current-session fallback
// reconstructs only complete finalized buckets from a contiguous source prefix.
// All other readers (including recovery and parity audits) use Store directly.
type DerivedReader struct {
	store             *Store
	resolve           HistoricalSourceResolver
	reconstruct       HistoricalReconstructor
	utcIDs            map[string]bool   // explicitly registered direct-market session policy
	utcReadOnlyIDs    map[string]bool   // additional UTC feeds, never partial cutover
	calendarIDs       map[string]string // explicitly registered non-synthetic calendar lanes
	calendars         *marketcalendar.Registry
	minuteOnlyIDs     map[string]bool // historical NSE/BSE watchlist, never live tick formation
	utcPartialFrom    time.Time       // authorized cutover, configured before serving
	indianPartialFrom time.Time
	indianPartialIDs  map[string]bool
	mu                sync.Mutex
	builds            map[derivedDayKey]*derivedBuild
	cache             map[derivedDayKey]derivedDay
	source            derivedSourceSnapshot
	sourceHits        atomic.Uint64
	sourceLoads       atomic.Uint64
	cachedBars        int
	hits              atomic.Uint64
	loads             atomic.Uint64
	joined            atomic.Uint64
	failures          atomic.Uint64
}

func NewDerivedReader(store *Store, resolve HistoricalSourceResolver, reconstruct HistoricalReconstructor) *DerivedReader {
	return NewDerivedReaderWithUTCInstruments(store, resolve, reconstruct, nil)
}

// Only direct instruments with a verified UTC session binding are admitted.
// An unknown ticker or provider prefix is not evidence of a 24-hour calendar.
func NewDerivedReaderWithUTCInstruments(store *Store, resolve HistoricalSourceResolver, reconstruct HistoricalReconstructor, ids map[string]bool) *DerivedReader {
	utcIDs := make(map[string]bool, len(ids))
	for id, enabled := range ids {
		if enabled {
			utcIDs[id] = true
		}
	}
	return &DerivedReader{store: store, resolve: resolve, reconstruct: reconstruct, utcIDs: utcIDs, cache: make(map[derivedDayKey]derivedDay), builds: make(map[derivedDayKey]*derivedBuild)}
}

// RegisterUTCReadOnlyInstruments admits certified continuous UTC feeds to
// absent-target reconstruction, without authorizing mixed-day cutover.
func (r *DerivedReader) RegisterUTCReadOnlyInstruments(ids map[string]bool) {
	r.utcReadOnlyIDs = make(map[string]bool, len(ids))
	for id, enabled := range ids {
		if enabled && !r.utcIDs[id] {
			r.utcReadOnlyIDs[id] = true
		}
	}
}

func (r *DerivedReader) utcInstrument(id string) bool {
	return r.utcIDs[id] || r.utcReadOnlyIDs[id]
}

// EnableUTCPartialTargetsFrom allows the cutover day to contain both
// retained legacy/fallback bars and canonical-derived missing buckets.
// Stored bars remain authoritative. Never use this for other instruments.
func (r *DerivedReader) EnableUTCPartialTargetsFrom(from time.Time) error {
	if from.IsZero() || !from.Equal(from.UTC().Truncate(24*time.Hour)) {
		return fmt.Errorf("UTC cutover requires a day boundary")
	}
	r.utcPartialFrom = from.UTC()
	return nil
}

// EnableIndianPartialTargetsFrom enables a read-only migration preview for
// explicitly configured live Indian identities. Existing stored bars win.
// No write suppression or retirement is authorized by this method.
func (r *DerivedReader) EnableIndianPartialTargetsFrom(from time.Time, ids map[string]bool) error {
	if from.IsZero() || !from.Equal(from.UTC().Truncate(24*time.Hour)) {
		return fmt.Errorf("Indian read cutover requires a UTC day boundary")
	}
	selected := make(map[string]bool, len(ids))
	for id, enabled := range ids {
		if !enabled {
			continue
		}
		if r.utcInstrument(id) || r.minuteOnlyIDs[id] || !(strings.HasPrefix(id, "NSE:") || strings.HasPrefix(id, "BSE:") || strings.HasPrefix(id, "QNEXT:")) {
			return fmt.Errorf("invalid Indian live read identity")
		}
		selected[id] = true
	}
	if len(selected) == 0 {
		return fmt.Errorf("Indian read cutover requires explicit instruments")
	}
	r.indianPartialFrom, r.indianPartialIDs = from.UTC(), selected
	return nil
}

func (r *DerivedReader) indianPartial(id string, day time.Time) bool {
	return r.indianPartialIDs[id] && !r.indianPartialFrom.IsZero() && !day.Before(r.indianPartialFrom)
}

// RegisterMinuteOnlyInstruments enables independently complete minute rollups
// for configured historical-only cash/index symbols, not arbitrary tickers.
// Set once before the HTTP server starts.
func (r *DerivedReader) RegisterMinuteOnlyInstruments(ids map[string]bool) {
	r.minuteOnlyIDs = make(map[string]bool, len(ids))
	for id, enabled := range ids {
		if enabled && (strings.HasPrefix(id, "NSE:") || strings.HasPrefix(id, "BSE:")) && !r.utcInstrument(id) {
			r.minuteOnlyIDs[id] = true
		}
	}
}

type DerivedStats struct {
	Entries     int    `json:"entries"`
	Bars        int    `json:"bars"`
	Hits        uint64 `json:"hits"`
	Loads       uint64 `json:"loads"`
	Joined      uint64 `json:"joined"`
	Failures    uint64 `json:"failures"`
	SourceHits  uint64 `json:"source_hits"`
	SourceLoads uint64 `json:"source_loads"`
	SourceBars  int    `json:"source_bars"`
}

func (r *DerivedReader) Stats() DerivedStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.expireCached(now)
	r.expireSource(now)
	return DerivedStats{Entries: len(r.cache), Bars: r.cachedBars, Hits: r.hits.Load(), Loads: r.loads.Load(), Joined: r.joined.Load(), Failures: r.failures.Load(),
		SourceHits: r.sourceHits.Load(), SourceLoads: r.sourceLoads.Load(), SourceBars: len(r.source.bars)}
}

// LoadRecentRange serves limited chart history from newest to oldest, with
// bounded per-page reconstruction. Never silently omit older canonical-only
// partitions merely because the requested window exceeds 30 UTC days.
// The caller enforces the public timeframe-specific range limit.
func (r *DerivedReader) LoadRecentRange(id, target string, from, to time.Time, limit int) ([]domain.Bar, error) {
	if limit <= 0 || limit > 5000 || from.IsZero() || to.IsZero() || !from.Before(to) {
		return r.LoadRange(id, target, from, to)
	}
	// Newest pages first: avoid reconstructing years of unused history.
	// Second-level partitions are much larger; scan at most one per page.
	pageDays := 7
	if strings.HasSuffix(target, "s") {
		pageDays = 1
	} else if r.calendarIDs[id] != "" {
		switch target {
		case "1M":
			pageDays = 32
		case "3M":
			pageDays = 94
		case "6M":
			pageDays = 186
		case "12M":
			pageDays = 367
		}
	}
	result := make([]domain.Bar, 0, limit)
	for end := to.UTC(); end.After(from); {
		start := end.Add(-time.Nanosecond).Truncate(24*time.Hour).AddDate(0, 0, 1-pageDays)
		if start.Before(from) {
			start = from
		}
		page, err := r.LoadRange(id, target, start, end)
		if err != nil {
			return nil, err
		}
		for i := len(page) - 1; i >= 0 && len(result) < limit; i-- {
			result = append(result, page[i])
		}
		if len(result) >= limit {
			break
		}
		end = start
	}
	// Do not retain a large page backing array for a tiny result.
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result, nil
}

func (r *DerivedReader) LoadRange(id, target string, from, to time.Time) ([]domain.Bar, error) {
	if from.IsZero() || to.IsZero() || !from.Before(to) || r.resolve == nil || r.reconstruct == nil {
		return r.store.LoadRange(id, target, from, to)
	}
	if calendarFrame(target) && r.calendarIDs[id] != "" {
		return r.loadCalendarRange(id, target, from, to)
	}
	sourceTF, supported := r.resolve(target)
	// Indian instruments keep their existing session policy. Direct feeds
	// use only explicitly registered UTC identities.
	if !supported || len(id) > 128 || (r.minuteOnlyIDs[id] && sourceTF != "1m") ||
		!(r.utcInstrument(id) || strings.HasPrefix(id, "QNEXT:") || strings.HasPrefix(id, "NSE:") || strings.HasPrefix(id, "BSE:")) {
		return r.store.LoadRange(id, target, from, to)
	}
	from, to = from.UTC(), to.UTC()
	day := from.Truncate(24 * time.Hour)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	// A chart may request a much larger range than the local retention
	// window (e.g. an hourly chart). Keep existing stored history, but bound
	// reconstruction to the latest 30 requested UTC partitions.
	lastDay := to.Add(-time.Nanosecond).Truncate(24 * time.Hour)
	if lastDay.After(today) {
		lastDay = today
	}
	firstDerived := lastDay.AddDate(0, 0, 1-derivedMaxDays)
	if day.Before(firstDerived) {
		day = firstDerived
	}
	var extra []domain.Bar
	for ; day.Before(to) && !day.After(today); day = day.AddDate(0, 0, 1) {
		// Stored target records remain authoritative. Certified partial reads
		// and exact subminute read repair may fill only absent timestamps.
		if !r.canDerive(id, target, day) {
			continue
		}
		bars, err := r.loadDerivedDay(id, sourceTF, target, day, day.Equal(today))
		// A concurrent durable append can invalidate a scan. Retry exactly
		// once; persistent failure must not return a successful partial range.
		if errors.Is(err, errDerivedSourceChanged) {
			bars, err = r.loadDerivedDay(id, sourceTF, target, day, day.Equal(today))
		}
		if err != nil {
			r.failures.Add(1)
			return nil, fmt.Errorf("%w: %s %s %s: %v", domain.ErrDerivedHistoryUnavailable, id, target, day.Format("2006-01-02"), err)
		}
		for _, bar := range bars {
			if !bar.OpenTime.Before(from) && bar.OpenTime.Before(to) {
				extra = append(extra, bar)
			}
		}
	}
	// Read the authoritative target after reconstruction, not before it:
	// a repair or correction may have committed during the source scan.
	stored, err := r.store.LoadRange(id, target, from, to)
	if err != nil || len(extra) == 0 {
		return stored, err
	}
	// Persisted records win at every matching timestamp.
	seen := make(map[int64]bool, len(stored))
	for _, bar := range stored {
		seen[bar.OpenTime.UnixMilli()] = true
	}
	var checkedDay time.Time
	var allowed bool
	for _, bar := range extra {
		barDay := bar.OpenTime.UTC().Truncate(24 * time.Hour)
		if !barDay.Equal(checkedDay) {
			checkedDay = barDay
			allowed = r.canDerive(id, target, barDay)
		}
		if allowed && !seen[bar.OpenTime.UnixMilli()] {
			stored = append(stored, bar)
		}
	}
	sort.Slice(stored, func(i, j int) bool { return stored[i].OpenTime.Before(stored[j].OpenTime) })
	return stored, nil
}

func (r *DerivedReader) canDerive(id, target string, day time.Time) bool {
	source, supported := r.resolve(target)
	// Exact subminute read repair is safe for registered UTC lanes too.
	// This does not grant minute-rollup cutover or write omission authority.
	secondReadRepair := supported && source == "5s" && !r.minuteOnlyIDs[id]
	if !secondReadRepair && !r.indianPartial(id, day) && (!r.utcIDs[id] || r.utcPartialFrom.IsZero() || day.Before(r.utcPartialFrom)) {
		return r.targetAbsent(id, target, day)
	}
	path := r.store.dayPath(id, target, day)
	// Do not bypass retired-reference semantics or suspicious paths.
	if _, err := os.Lstat(path + ".ref"); !os.IsNotExist(err) {
		return false
	}
	for _, name := range []string{path, path + ".gz"} {
		info, err := os.Lstat(name)
		if !os.IsNotExist(err) && (err != nil || !info.Mode().IsRegular()) {
			return false
		}
	}
	return true
}

func (r *DerivedReader) targetAbsent(id, target string, day time.Time) bool {
	path := r.store.dayPath(id, target, day)
	_, plainErr := os.Lstat(path)
	_, gzipErr := os.Lstat(path + ".gz")
	_, refErr := os.Lstat(path + ".ref")
	return os.IsNotExist(plainErr) && os.IsNotExist(gzipErr) && os.IsNotExist(refErr)
}

type derivedSourceIdentity struct {
	plain, compressed os.FileInfo
}

func (i derivedSourceIdentity) equal(other derivedSourceIdentity) bool {
	return sameDerivedFile(i.plain, other.plain) && sameDerivedFile(i.compressed, other.compressed)
}

func derivedSourceFiles(path string) (derivedSourceIdentity, bool) {
	var identity derivedSourceIdentity
	if _, err := os.Lstat(path + ".ref"); !os.IsNotExist(err) {
		return identity, false
	}
	var size int64
	for _, compressed := range []bool{false, true} {
		name := path
		if compressed {
			name += ".gz"
		}
		info, err := os.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > derivedMaxSourceBytes-size {
			return identity, false
		}
		size += info.Size()
		if compressed {
			identity.compressed = info
		} else {
			identity.plain = info
		}
	}
	return identity, size > 0
}

func sameDerivedFile(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func derivedTTL(key derivedDayKey) time.Duration {
	if key.current {
		return 5 * time.Second
	}
	return derivedCacheTTL
}

// Caller owns r.mu. Bounded map scan; no extra timer or disk I/O.
func (r *DerivedReader) expireCached(now time.Time) {
	for key, entry := range r.cache {
		if now.Sub(entry.at) >= derivedTTL(key) {
			r.removeCached(key)
		}
	}
}

func (r *DerivedReader) cached(key derivedDayKey, info derivedSourceIdentity, now time.Time) ([]domain.Bar, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.cache[key]
	if !ok || now.Sub(entry.at) >= derivedTTL(key) || !entry.info.equal(info) {
		r.removeCached(key)
		return nil, false
	}
	r.hits.Add(1)
	return entry.bars, true
}

func (r *DerivedReader) loadDerivedDay(id, sourceTF, target string, day time.Time, current bool) (bars []domain.Bar, err error) {
	path := r.store.dayPath(id, sourceTF, day)
	info, ok := derivedSourceFiles(path)
	if !ok {
		if partitionMissing(path) {
			return nil, nil
		}
		return nil, errors.New("canonical source partition is unreadable or exceeds its identity budget")
	}
	key := derivedDayKey{id: id, timeframe: target, day: day.Format("2006-01-02"), current: current, calendar: marketcalendar.PolicyVersion()}
	now := time.Now()
	if bars, ok := r.cached(key, info, now); ok {
		if r.canDerive(id, target, day) {
			return bars, nil
		}
		return nil, nil
	}
	// At most two independent source lanes may build concurrently. Targets
	// sharing the same source partition still serialize and reuse its snapshot.
	// Same-target readers receive the completed result, including errors.
	lane := derivedDayKey{id: id, timeframe: sourceTF, day: key.day}
	var build *derivedBuild
	var timer *time.Timer
	for {
		r.mu.Lock()
		waiting := r.builds[lane]
		if waiting == nil && len(r.builds) < 2 {
			build = &derivedBuild{key: key, done: make(chan struct{}), info: info}
			r.builds[lane] = build
			r.mu.Unlock()
			break
		}
		if waiting == nil {
			for _, active := range r.builds {
				waiting = active
				break
			}
		}
		same := waiting.key == key
		r.mu.Unlock()
		if same {
			r.joined.Add(1)
		}
		if timer == nil {
			timer = time.NewTimer(500 * time.Millisecond)
			defer timer.Stop()
		}
		select {
		case <-waiting.done:
			if !r.canDerive(id, target, day) {
				return nil, nil
			}
			after, stable := derivedSourceFiles(path)
			if !stable {
				return nil, errDerivedSourceChanged
			}
			if same && waiting.info.equal(after) {
				return waiting.bars, waiting.err
			}
			if cached, ok := r.cached(key, after, time.Now()); ok {
				return cached, nil
			}
			info = after
		case <-timer.C:
			return nil, errors.New("derived reconstruction admission timed out")
		}
		select {
		case <-timer.C:
			return nil, errors.New("derived reconstruction admission timed out")
		default:
		}
	}
	defer func() {
		r.mu.Lock()
		build.bars, build.err = bars, err
		delete(r.builds, lane)
		close(build.done)
		r.mu.Unlock()
	}()
	// A prior builder may have finished between the first cache check and
	// acquisition. Reuse only if the underlying source identity still matches.
	if current, stable := derivedSourceFiles(path); stable && info.equal(current) {
		if bars, ok := r.cached(key, current, time.Now()); ok && r.canDerive(id, target, day) {
			return bars, nil
		}
	}
	source, err := r.sharedBoundedSource(id, sourceTF, day, current, info)
	if err != nil {
		return nil, err
	}
	if len(source) == 0 {
		return nil, nil
	}
	policy := candle.New("history-derived-read")
	if r.utcInstrument(id) {
		policy = candle.NewWithUTCInstruments("history-derived-read", map[string]bool{id: true})
	}
	for _, bar := range source {
		policy.ObserveSourceExpiry(domain.Tick{InstrumentID: id, EventTime: bar.OpenTime, SourceExpiry: bar.SourceExpiry})
	}
	start, end := policy.InstrumentSessionBounds(id, source[0].OpenTime)
	step, err := candle.ParseTimeframe(sourceTF)
	// Direct markets may have started mid-day or have bounded REST repairs.
	// Permit independently complete UTC buckets, never fill a missing child.
	// Indian minute rollups retain the complete-session/prefix gate unless
	// certified. Exact second buckets may be read-repaired without cutover.
	utc := r.utcInstrument(id)
	minuteOnly := r.minuteOnlyIDs[id] && sourceTF == "1m"
	indianPartial := r.indianPartial(id, day) || (sourceTF == "5s" && !utc && !minuteOnly)
	sparse := utc || minuteOnly || indianPartial
	if err != nil || step <= 0 || end.Sub(start)%step != 0 ||
		len(source) > int(end.Sub(start)/step) || (!sparse && !current && len(source) != int(end.Sub(start)/step)) ||
		!start.UTC().Truncate(24*time.Hour).Equal(day) {
		return nil, nil
	}
	for i, bar := range source {
		if !bar.Final || (!sparse && !bar.OpenTime.Equal(start.Add(time.Duration(i)*step))) ||
			(sparse && (bar.OpenTime.Before(start) || !bar.OpenTime.Before(end) ||
				(i > 0 && !bar.OpenTime.After(source[i-1].OpenTime)))) ||
			!bar.CloseTime.Equal(bar.OpenTime.Add(step)) ||
			(current && bar.CloseTime.After(now)) {
			return nil, nil
		}
		if !sparse && ((bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered) ||
			(bar.VolumeSource != "" && bar.VolumeSource != "FUTURES_PROXY")) {
			return nil, nil
		}
	}
	if sparse {
		// Reject unsupported volume units and non-final-quality inputs per
		// bucket, not per day. A gap must not suppress unrelated valid bars.
		filtered := source[:0]
		for _, bar := range source {
			volumeOK := bar.VolumeSource == "" || (utc && strings.EqualFold(bar.AuthorityProvider, "okx") &&
				strings.HasPrefix(bar.VolumeSource, "OKX_") && strings.HasSuffix(bar.VolumeSource, "_CONTRACT_TRADES")) ||
				(utc && strings.EqualFold(bar.AuthorityProvider, "bitunix") &&
					bar.VolumeSource == "BITUNIX_BASE_TRADES" && bar.VolumeStatus == "OBSERVED")
			if indianPartial {
				volumeOK = bar.VolumeSource == "" || bar.VolumeSource == "FUTURES_PROXY"
			}
			if minuteOnly {
				volumeOK = strings.EqualFold(bar.AuthorityProvider, "upstox") &&
					((bar.VolumeSource == "" && bar.Volume == 0) ||
						(bar.VolumeSource == "UPSTOX_EQUITY_HISTORICAL" && bar.VolumeStatus == "OBSERVED"))
			}
			if volumeOK && (bar.Quality == domain.QualityGood || bar.Quality == domain.QualityRecovered) {
				filtered = append(filtered, bar)
			}
		}
		source = filtered
		if len(source) == 0 {
			return nil, nil
		}
	}
	// A live prefix may end partway through one target bucket. Exclude
	// only that unfinished suffix; never fill a gap or synthesize a child.
	if current {
		last := source[len(source)-1]
		open, closeAt, bucketErr := policy.BucketForInstrument(id, last.OpenTime, target)
		if bucketErr != nil {
			return nil, nil
		}
		if last.CloseTime.Before(closeAt) {
			n := sort.Search(len(source), func(i int) bool {
				return !source[i].OpenTime.Before(open)
			})
			source = source[:n]
		}
		if len(source) == 0 {
			return nil, nil
		}
	}
	bars, incomplete, err := r.reconstruct(id, target, source, policy)
	if err != nil {
		return nil, err
	}
	after, stable := derivedSourceFiles(path)
	if !stable || !info.equal(after) || key.calendar != marketcalendar.PolicyVersion() {
		return nil, errDerivedSourceChanged
	}
	if (!sparse && incomplete != 0) || len(bars) == 0 || !r.canDerive(id, target, day) {
		return nil, nil
	}
	r.mu.Lock()
	r.storeCached(key, derivedDay{info: after, bars: bars, at: time.Now()})
	r.mu.Unlock()
	r.loads.Add(1)
	return bars, nil
}

// Caller owns r.mu. Account for replacement and invalidation as well as eviction.
func (r *DerivedReader) removeCached(key derivedDayKey) {
	if entry, ok := r.cache[key]; ok {
		r.cachedBars -= len(entry.bars)
		delete(r.cache, key)
	}
}

func (r *DerivedReader) storeCached(key derivedDayKey, entry derivedDay) {
	r.expireCached(entry.at)
	r.removeCached(key)
	if len(entry.bars) > derivedMaxCachedBars {
		return
	}
	for len(r.cache) >= derivedMaxEntries || r.cachedBars+len(entry.bars) > derivedMaxCachedBars {
		var oldest derivedDayKey
		var at time.Time
		for k, prior := range r.cache {
			if at.IsZero() || prior.at.Before(at) {
				oldest, at = k, prior.at
			}
		}
		r.removeCached(oldest)
	}
	r.cache[key] = entry
	r.cachedBars += len(entry.bars)
}

// Caller holds r.mu.
func (r *DerivedReader) expireSource(now time.Time) {
	if now.Sub(r.source.at) >= derivedTTL(r.source.key) {
		r.source = derivedSourceSnapshot{}
	}
}

func (r *DerivedReader) sharedBoundedSource(id, tf string, day time.Time, current bool, info derivedSourceIdentity) ([]domain.Bar, error) {
	// Only durable current-day sources may be shared by file identity.
	// Legacy optimistic cache data can contain uncommitted corrections.
	current = current || r.store.isCurrentDay(day)
	if current && tf != "5s" && !r.requiresDurableSource(id, day) {
		return r.loadBoundedSource(id, tf, day)
	}
	key := derivedDayKey{id: id, timeframe: tf, day: day.Format("2006-01-02"), current: current}
	path := r.store.dayPath(id, tf, day)
	now := time.Now()
	r.mu.Lock()
	r.expireSource(now)
	entry := r.source
	r.mu.Unlock()
	if entry.key == key && entry.info.equal(info) {
		if after, ok := derivedSourceFiles(path); !ok || !info.equal(after) {
			return nil, errDerivedSourceChanged
		}
		r.sourceHits.Add(1)
		// Sparse filtering is in-place. Keep the cached slice immutable.
		return append([]domain.Bar(nil), entry.bars...), nil
	}
	bars, err := r.loadBoundedSource(id, tf, day)
	if err != nil {
		return nil, err
	}
	if after, ok := derivedSourceFiles(path); !ok || !info.equal(after) {
		return nil, errDerivedSourceChanged
	}
	r.sourceLoads.Add(1)
	if len(bars) > 0 && len(bars) <= 17280 {
		r.mu.Lock()
		r.source = derivedSourceSnapshot{key: key, info: info, bars: append([]domain.Bar(nil), bars...), at: time.Now()}
		r.mu.Unlock()
	}
	return bars, nil
}

// Preserve current-day cache semantics but bound any new disk hydration,
// including the combined decoded gzip base and plain correction overlay.
// The closed-partition lock remains shared with the retirement worker.
func (r *DerivedReader) loadBoundedSource(id, tf string, day time.Time) ([]domain.Bar, error) {
	unlock, err := retention.LockClosed(r.store.root, day.UTC().Truncate(24*time.Hour), time.Now())
	if err != nil {
		return nil, err
	}
	defer unlock()
	budget := int64(derivedMaxSourceBytes)
	// Certified partial targets and permanent history require durable source
	// authority. The optimistic current-day cache may contain a queued
	// correction not represented by the physical source fingerprint.
	if tf == "5s" || r.requiresDurableSource(id, day) {
		return r.store.loadDayDisk(id, tf, day, &budget)
	}
	return r.store.loadDay(id, tf, day, true, &budget)
}

func (r *DerivedReader) requiresDurableSource(id string, day time.Time) bool {
	return r.store.permanentHistory || r.indianPartial(id, day) ||
		(r.utcIDs[id] && !r.utcPartialFrom.IsZero() && !day.Before(r.utcPartialFrom))
}
