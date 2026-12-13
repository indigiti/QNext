package history

import (
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// Verified omission is deliberately fail-closed: a fresh, exclusively owned
// source partition and exact durable children are required. No disk scan or
// unbounded source cache is introduced into the write path.
type canonicalOmission struct {
	from        time.Time
	ids         map[string]bool
	resolve     HistoricalSourceResolver
	reconstruct HistoricalReconstructor
	equal       func(domain.Bar, domain.Bar) bool

	mu      sync.Mutex
	day     time.Time
	sources map[omissionLane]*durableSourceLane
	omitted atomic.Uint64
	held    atomic.Uint64
}

type omissionLane struct {
	id, tf string
}

type durableSourceLane struct {
	blocked bool
	info    derivedSourceIdentity
	bars    []domain.Bar
	step    time.Duration
}

type VerifiedOmissionStats struct {
	Enabled bool      `json:"enabled"`
	From    time.Time `json:"from_utc,omitempty"`
	Omitted uint64    `json:"omitted_records"`
	Held    uint64    `json:"held_candidate_records"`
}

// Configure before any producer starts, with the same read cutover and
// instrument scope. The existing reader reconstructs only the latest 30
// requested days, so a verified rolling intraday retention policy is required.
func (s *Store) EnableVerifiedCanonicalOmission(from time.Time, ids map[string]bool,
	resolve HistoricalSourceResolver, reconstruct HistoricalReconstructor, equal func(domain.Bar, domain.Bar) bool) error {
	if s == nil || s.permanentHistory || (!s.rollingExpiry && !retention.Enabled()) {
		return errors.New("verified omission requires configured rolling intraday retention")
	}
	if from.IsZero() || !from.Equal(from.UTC().Truncate(24*time.Hour)) ||
		resolve == nil || reconstruct == nil || equal == nil {
		return errors.New("verified omission requires a UTC cutover and parity contract")
	}
	if s.omission != nil {
		return errors.New("verified omission is already configured")
	}
	selected := make(map[string]bool)
	for id, enabled := range ids {
		if !enabled {
			continue
		}
		if !(strings.HasPrefix(id, "NSE:") || strings.HasPrefix(id, "BSE:") || strings.HasPrefix(id, "QNEXT:")) {
			return errors.New("verified omission requires explicitly configured Indian live identities")
		}
		selected[id] = true
	}
	if len(selected) == 0 || len(selected) > 32 {
		return errors.New("verified omission requires 1 to 32 explicit identities")
	}
	s.omission = &canonicalOmission{from: from.UTC(), ids: selected, resolve: resolve, reconstruct: reconstruct, equal: equal}
	return nil
}

func (s *Store) VerifiedCanonicalOmissionStats() VerifiedOmissionStats {
	if s.omission == nil {
		return VerifiedOmissionStats{}
	}
	p := s.omission
	return VerifiedOmissionStats{Enabled: true, From: p.from, Omitted: p.omitted.Load(), Held: p.held.Load()}
}

func (s *Store) omissionScoped(bar domain.Bar) bool {
	p := s.omission
	return p != nil && p.ids[bar.InstrumentID] && !bar.OpenTime.Before(p.from) && s.isCurrentDay(bar.OpenTime)
}

func (s *Store) omissionCandidate(bar domain.Bar) bool {
	return s.omissionScoped(bar) && domain.ClassifyCandleStorage(bar) == domain.StorageDerivedCandidate
}

// Potentially omitted finals must not enter the authoritative target cache
// before the durable writer decides. Otherwise an omitted cache entry could
// mask a later canonical correction until the process restarts.
func (s *Store) observeAcceptedBar(bar domain.Bar) {
	if !s.omissionCandidate(bar) {
		s.observeBar(bar)
	}
}

func partitionMissing(path string) bool {
	for _, name := range []string{path, path + ".gz", path + ".ref"} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// All callers of the shared append path serialize scoped evidence changes.
// Non-scoped writes retain the old path with no proof cache or additional I/O.
func (s *Store) appendVerifiedBatch(bars []domain.Bar) error {
	p := s.omission
	first := bars[0]
	path := s.dayPath(first.InstrumentID, first.Timeframe, first.OpenTime)
	for _, bar := range bars {
		if err := validateBar(bar); err != nil {
			return err
		}
		if s.dayPath(bar.InstrumentID, bar.Timeframe, bar.OpenTime) != path ||
			bar.InstrumentID != first.InstrumentID || bar.Timeframe != first.Timeframe {
			return errors.New("history batch must target one file")
		}
	}
	// Canonical 1s, independent seconds, calendar bars and protected-only
	// batches do not need the proof mutex or filesystem identity checks.
	needsProof := first.Timeframe == "5s" || first.Timeframe == "1m"
	for _, bar := range bars {
		needsProof = needsProof || s.omissionCandidate(bar)
	}
	if !needsProof {
		return s.appendPhysicalBatch(bars)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	day := first.OpenTime.UTC().Truncate(24 * time.Hour)
	if !day.Equal(p.day) {
		p.day = day
		p.sources = make(map[omissionLane]*durableSourceLane)
	}

	// An existing or externally modified source partition is not exclusively
	// proven by this process. Retain writes for that lane until the next day.
	var lane *durableSourceLane
	if first.Timeframe == "5s" || first.Timeframe == "1m" {
		key := omissionLane{first.InstrumentID, first.Timeframe}
		lane = p.sources[key]
		if lane == nil {
			lane = &durableSourceLane{blocked: !partitionMissing(path), step: 5 * time.Second}
			size := 16
			if first.Timeframe == "1m" {
				lane.step, size = time.Minute, 256
			}
			if !lane.blocked {
				lane.bars = make([]domain.Bar, size)
			}
			p.sources[key] = lane
		} else if !lane.blocked {
			info, ok := derivedSourceFiles(path)
			if !ok || !lane.info.equal(info) {
				lane.blocked, lane.bars = true, nil
			}
		}
	}

	// Never omit a partial batch, a protected correction, or a target with
	// existing durable history. That conservative target guard preserves
	// mixed-day authority without scanning disk on each derived final.
	allProven := lane == nil && partitionMissing(path)
	var candidates uint64
	for _, bar := range bars {
		if s.omissionCandidate(bar) {
			candidates++
			if allProven && !p.proves(s, bar) {
				allProven = false
			}
		} else {
			allProven = false
		}
	}
	if allProven && candidates == uint64(len(bars)) {
		p.omitted.Add(candidates)
		return nil
	}

	if err := s.appendPhysicalBatch(bars); err != nil {
		return err
	}
	p.held.Add(candidates)
	if lane != nil && !lane.blocked {
		info, ok := derivedSourceFiles(path)
		if !ok || info.plain == nil || info.compressed != nil {
			lane.blocked, lane.bars = true, nil
		} else {
			lane.info = info
			for _, bar := range bars {
				slot := lane.slot(bar.OpenTime)
				old := lane.bars[slot]
				if old.OpenTime.IsZero() || old.OpenTime.Before(bar.OpenTime) ||
					(old.OpenTime.Equal(bar.OpenTime) && bar.Revision >= old.Revision) {
					lane.bars[slot] = bar
				}
			}
		}
	}
	for _, bar := range bars {
		if s.omissionCandidate(bar) {
			s.observeBar(bar)
		}
	}
	return nil
}

func (l *durableSourceLane) slot(at time.Time) int {
	n := at.Unix() / int64(l.step/time.Second)
	return int((n%int64(len(l.bars)) + int64(len(l.bars))) % int64(len(l.bars)))
}

func (p *canonicalOmission) proves(s *Store, target domain.Bar) bool {
	tf, supported := p.resolve(target.Timeframe)
	if !supported {
		return false
	}
	lane := p.sources[omissionLane{target.InstrumentID, tf}]
	if lane == nil || lane.blocked || len(lane.bars) == 0 {
		return false
	}
	info, ok := derivedSourceFiles(s.dayPath(target.InstrumentID, tf, target.OpenTime))
	if !ok || !lane.info.equal(info) {
		lane.blocked, lane.bars = true, nil
		return false
	}
	width := target.CloseTime.Sub(target.OpenTime)
	if width <= 0 || width%lane.step != 0 || width/lane.step > time.Duration(len(lane.bars)) {
		return false
	}
	if !target.CloseTime.Add(-time.Nanosecond).UTC().Truncate(24 * time.Hour).Equal(p.day) {
		return false
	}
	children := make([]domain.Bar, 0, int(width/lane.step))
	for at := target.OpenTime; at.Before(target.CloseTime); at = at.Add(lane.step) {
		bar := lane.bars[lane.slot(at)]
		if !bar.OpenTime.Equal(at) || !bar.CloseTime.Equal(at.Add(lane.step)) ||
			bar.InstrumentID != target.InstrumentID || bar.Timeframe != tf || !bar.Final ||
			(bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered) ||
			(bar.VolumeSource != "" && bar.VolumeSource != "FUTURES_PROXY") {
			return false
		}
		children = append(children, bar)
	}
	derived, incomplete, err := p.reconstruct(target.InstrumentID, target.Timeframe, children, candle.New("verified-omission"))
	return err == nil && incomplete == 0 && len(derived) == 1 && p.equal(target, derived[0])
}
