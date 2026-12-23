package pipeline

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type HistoryWriter interface {
	AppendBar(domain.Bar) error
}

type AsyncHistoryWriter interface {
	AppendBarAsync(domain.Bar) error
}

type CarryHealth = func(instrumentID string, lastTick domain.Tick, at time.Time) bool

type SubminuteSnapshot struct {
	Enabled             bool              `json:"enabled"`
	SourceTimeframe     string            `json:"source_timeframe,omitempty"`
	FiveSecondFinals    uint64            `json:"five_second_finals"`
	CarryForwardFinals  uint64            `json:"carry_forward_finals"`
	ClockAdvanceCalls   uint64            `json:"clock_advance_calls"`
	OutOfSessionTicks   uint64            `json:"out_of_session_ticks"`
	OutOfSessionVolume  uint64            `json:"out_of_session_volume"`
	FinalizedByInterval map[string]uint64 `json:"finalized_by_interval,omitempty"`
	IncompleteBuckets   map[string]uint64 `json:"incomplete_buckets,omitempty"`
	Integrity           IntegritySnapshot `json:"integrity"`
}

type Pipeline struct {
	mu sync.Mutex

	candles   *candle.Engine
	rollups   *rollupEngine
	subminute *subminuteRollupEngine
	history   HistoryWriter
	integrity *integrityLedger

	direct           []string
	subminuteDerived []string
	derived          []string
	hasCanonical1s   bool
	oneSecondIDs     map[string]bool
	hasCanonical5s   bool
	lastTicks        map[string]domain.Tick
	derivedOnlyFrom  time.Time // configured before direct pipeline starts
	derivedOnlyIDs   map[string]bool
	stats            SubminuteSnapshot
}

func New(candles *candle.Engine, history HistoryWriter, timeframes []string) (*Pipeline, error) {
	if candles == nil {
		return nil, errors.New("candle engine is required")
	}
	if len(timeframes) == 0 {
		return nil, errors.New("at least one timeframe is required")
	}

	hasOneSecond := false
	hasOneMinute := false
	hasFiveSeconds := false
	var direct []string
	var subminuteDerived []string
	var derived []string
	for _, timeframe := range timeframes {
		if err := candle.ValidateTimeframe(timeframe); err != nil {
			return nil, err
		}
		switch {
		case timeframe == "1s":
			hasOneSecond = true
			direct = append(direct, timeframe)
		case timeframe == "5s":
			hasFiveSeconds = true
			direct = append(direct, timeframe)
		case timeframe == "10s" || timeframe == "15s" || timeframe == "30s" || timeframe == "45s":
			subminuteDerived = append(subminuteDerived, timeframe)
		case timeframe == "1m":
			hasOneMinute = true
			subminuteDerived = append(subminuteDerived, timeframe)
		case strings.HasSuffix(timeframe, "s"):
			direct = append(direct, timeframe)
		case timeframe == "1W" || strings.HasSuffix(timeframe, "M"):
			direct = append(direct, timeframe)
		default:
			derived = append(derived, timeframe)
		}
	}
	if len(derived) > 0 && !hasOneMinute {
		return nil, errors.New("1m is required when derived candle timeframes are enabled")
	}
	if len(subminuteDerived) > 0 && !hasFiveSeconds {
		direct = append([]string{"5s"}, direct...)
		hasFiveSeconds = true
	}

	stats := SubminuteSnapshot{
		Enabled:             hasFiveSeconds && len(subminuteDerived) > 0,
		SourceTimeframe:     "5s",
		FinalizedByInterval: make(map[string]uint64),
		IncompleteBuckets:   make(map[string]uint64),
	}
	return &Pipeline{
		candles:          candles,
		rollups:          newRollupEngine("candle-rollup-v2-incremental", candles),
		subminute:        newSubminuteRollupEngine(candles),
		history:          history,
		integrity:        newIntegrityLedger(),
		direct:           append([]string(nil), direct...),
		subminuteDerived: append([]string(nil), subminuteDerived...),
		derived:          append([]string(nil), derived...),
		hasCanonical1s:   hasOneSecond,
		hasCanonical5s:   hasFiveSeconds,
		lastTicks:        make(map[string]domain.Tick),
		stats:            stats,
	}, nil
}

// NewWithOneSecondSelection shares the same candle engine and clock while
// limiting the optional 1s lane to an immutable set of instrument identities.
// A nil selection in New preserves the existing all-instrument behavior.
func NewWithOneSecondSelection(candles *candle.Engine, history HistoryWriter, timeframes []string, ids map[string]bool) (*Pipeline, error) {
	p, err := New(candles, history, timeframes)
	if err != nil {
		return nil, err
	}
	p.oneSecondIDs = make(map[string]bool, len(ids))
	for id, enabled := range ids {
		if id == "" || (enabled && !p.hasCanonical1s) {
			return nil, errors.New("invalid 1s instrument selection")
		}
		if enabled {
			p.oneSecondIDs[id] = true
		}
	}
	return p, nil
}

func (p *Pipeline) oneSecondEnabled(id string) bool {
	return p.oneSecondIDs == nil || p.oneSecondIDs[id]
}

func (p *Pipeline) ApplyTick(tick domain.Tick) ([]domain.Bar, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Quotes may continue after the regular market session. Feedstatus/raw
	// capture still see them via MarketSink.Observer, but they must not create
	// invalid 5s/15s buckets or turn a healthy provider connection into a
	// reconnect/recovery loop.
	p.candles.ObserveSourceExpiry(tick)
	if (p.hasCanonical1s || p.hasCanonical5s) && !tick.EventTime.IsZero() && !p.candles.InInstrumentSession(tick.InstrumentID, tick.EventTime) {
		p.stats.OutOfSessionTicks++
		return nil, nil
	}

	// A delayed observation must not rewind the clock's health or gap cursor.
	previous, hadPrevious := p.lastTicks[tick.InstrumentID]
	if !hadPrevious || !tick.EventTime.Before(previous.EventTime) {
		p.lastTicks[tick.InstrumentID] = tick
	}
	var updates []domain.Bar
	var fiveSecondUpdates []domain.Bar

	for _, timeframe := range p.direct {
		if timeframe == "1s" && !p.oneSecondEnabled(tick.InstrumentID) {
			continue
		}
		bars, err := p.candles.Apply(tick, timeframe)
		if err != nil {
			if errors.Is(err, candle.ErrLateTick) {
				continue
			}
			return nil, fmt.Errorf("apply %s candle: %w", timeframe, err)
		}
		if timeframe == "5s" {
			fiveSecondUpdates = append(fiveSecondUpdates, bars...)
		}
		for _, bar := range bars {
			if err := p.persistFinal(bar); err != nil {
				return nil, err
			}
			p.observeFinal(bar)
			updates = append(updates, bar)
		}
	}

	// Record skipped closed buckets even if the next real tick arrives before
	// the clock observes the outage. The newly forming bucket is excluded.
	if p.hasCanonical5s && hadPrevious && tick.EventTime.After(previous.EventTime) {
		p.observeMissingSince(tick.InstrumentID, previous, tick.EventTime)
	}

	derivedUpdates, err := p.applyFiveSecondUpdates(fiveSecondUpdates)
	if err != nil {
		return nil, err
	}
	updates = append(updates, derivedUpdates...)
	return updates, nil
}

// ApplyVolume overlays a volume delta onto the target instrument without
// changing its canonical price state or carry-forward health clock.
func (p *Pipeline) ApplyVolume(tick domain.Tick) ([]domain.Bar, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if (p.hasCanonical1s || p.hasCanonical5s) && !tick.EventTime.IsZero() && !p.candles.InInstrumentSession(tick.InstrumentID, tick.EventTime) {
		p.stats.OutOfSessionVolume++
		return nil, nil
	}

	var updates []domain.Bar
	var fiveSecondUpdates []domain.Bar

	for _, timeframe := range p.direct {
		if timeframe == "1s" && !p.oneSecondEnabled(tick.InstrumentID) {
			continue
		}
		bars, err := p.candles.ApplyVolume(tick, timeframe)
		if err != nil {
			if errors.Is(err, candle.ErrLateTick) {
				continue
			}
			return nil, fmt.Errorf("apply %s volume overlay: %w", timeframe, err)
		}
		if timeframe == "5s" {
			fiveSecondUpdates = append(fiveSecondUpdates, bars...)
		}
		for _, bar := range bars {
			if err := p.persistFinal(bar); err != nil {
				return nil, err
			}
			p.observeFinal(bar)
			updates = append(updates, bar)
		}
	}

	derivedUpdates, err := p.applyFiveSecondUpdates(fiveSecondUpdates)
	if err != nil {
		return nil, err
	}
	updates = append(updates, derivedUpdates...)
	return updates, nil
}

// AdvanceClock closes configured canonical 1s and 5s buckets using the same clock.
// Carry bars require an explicit health predicate in production. When health
// is false, empty expected 5s buckets remain absent and are recorded MISSING
// rather than fabricating flat market data.
func (p *Pipeline) AdvanceClock(at time.Time, healthy CarryHealth) ([]domain.Bar, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if (!p.hasCanonical1s && !p.hasCanonical5s) || at.IsZero() {
		return nil, nil
	}
	at = at.UTC()
	p.stats.ClockAdvanceCalls++
	var updates []domain.Bar
	var fiveSecondUpdates []domain.Bar
	for instrumentID, lastTick := range p.lastTicks {
		carry := defaultCarryHealthy(lastTick, at)
		if healthy != nil {
			carry = healthy(instrumentID, lastTick, at)
		}
		if !p.candles.InInstrumentSession(instrumentID, at) {
			carry = false
		}
		if p.hasCanonical1s && p.oneSecondEnabled(instrumentID) {
			bars, err := p.candles.Advance(instrumentID, "1s", at, carry)
			if err != nil {
				return nil, fmt.Errorf("advance 1s candle for %s: %w", instrumentID, err)
			}
			for _, bar := range bars {
				if err := p.persistFinal(bar); err != nil {
					return nil, err
				}
				p.observeFinal(bar)
				updates = append(updates, bar)
			}
		}
		if !p.hasCanonical5s {
			continue
		}
		bars, err := p.candles.Advance(instrumentID, "5s", at, carry)
		if err != nil {
			return nil, fmt.Errorf("advance 5s candle for %s: %w", instrumentID, err)
		}
		for _, bar := range bars {
			if err := p.persistFinal(bar); err != nil {
				return nil, err
			}
			p.observeFinal(bar)
			fiveSecondUpdates = append(fiveSecondUpdates, bar)
			updates = append(updates, bar)
		}
		if !carry {
			p.observeMissingSince(instrumentID, lastTick, at)
		}
	}
	derivedUpdates, err := p.applyFiveSecondUpdates(fiveSecondUpdates)
	if err != nil {
		return nil, err
	}
	updates = append(updates, derivedUpdates...)
	return updates, nil
}

func defaultCarryHealthy(lastTick domain.Tick, at time.Time) bool {
	if lastTick.EventTime.IsZero() || lastTick.Price <= 0 || at.Before(lastTick.EventTime) {
		return false
	}
	if lastTick.Quality == domain.QualityInvalid ||
		lastTick.Quality == domain.QualityDegraded ||
		lastTick.Quality == domain.QualityStale {
		return false
	}
	return at.Sub(lastTick.EventTime.UTC()) <= 8*time.Second
}

func (p *Pipeline) observeMissingSince(instrumentID string, lastTick domain.Tick, at time.Time) {
	// Never count the closed-session wall clock as a stream of missing
	// market candles. Bound observations to the last real tick's session,
	// so an overnight restart cannot generate tens of thousands of gaps.
	if !p.candles.InInstrumentSession(instrumentID, lastTick.EventTime) {
		return
	}
	_, sessionClose := p.candles.InstrumentSessionBounds(instrumentID, lastTick.EventTime)
	if at.After(sessionClose) {
		at = sessionClose
	}
	if !at.After(lastTick.EventTime) {
		return
	}
	open, closeAt, err := p.candles.BucketForInstrument(instrumentID, lastTick.EventTime.UTC(), "5s")
	if err != nil || !closeAt.After(open) {
		return
	}
	// Count the complete missing run in O(1), without walking every bucket
	// from the last live tick on each 100ms finalization-clock cycle.
	if latest, ok := p.integrity.latest[instrumentID]; ok {
		next := time.UnixMilli(latest.OpenTimeMS).UTC().Add(5 * time.Second)
		if next.After(closeAt) {
			closeAt = next
		}
	}
	count := at.Sub(closeAt) / (5 * time.Second)
	if count > 0 {
		lastOpen := closeAt.Add((count - 1) * 5 * time.Second)
		p.integrity.observeMissingRun(instrumentID, lastOpen, lastOpen.Add(5*time.Second), uint64(count))
	}
}

func (p *Pipeline) applyFiveSecondUpdates(fiveSecondUpdates []domain.Bar) ([]domain.Bar, error) {
	var updates []domain.Bar
	var oneMinuteUpdates []domain.Bar
	for _, source := range fiveSecondUpdates {
		for _, timeframe := range p.subminuteDerived {
			bars, err := p.subminute.Apply(source, timeframe)
			if err != nil {
				return nil, fmt.Errorf("roll up canonical 5s to %s: %w", timeframe, err)
			}
			for _, bar := range bars {
				if err := p.persistFinal(bar); err != nil {
					return nil, err
				}
				p.observeFinal(bar)
				if timeframe == "1m" {
					oneMinuteUpdates = append(oneMinuteUpdates, bar)
				}
				updates = append(updates, bar)
			}
		}
	}

	for _, minuteBar := range oneMinuteUpdates {
		for _, timeframe := range p.derived {
			bars, err := p.rollups.Apply(minuteBar, timeframe)
			if err != nil {
				return nil, fmt.Errorf("roll up %s candle: %w", timeframe, err)
			}
			for _, bar := range bars {
				if err := p.persistFinal(bar); err != nil {
					return nil, err
				}
				updates = append(updates, bar)
			}
		}
	}
	return updates, nil
}

func (p *Pipeline) observeFinal(bar domain.Bar) {
	if !bar.Final {
		return
	}
	if bar.Timeframe == "5s" {
		p.stats.FiveSecondFinals++
		if bar.CarryForward {
			p.stats.CarryForwardFinals++
		}
		p.integrity.observeBar(bar)
		return
	}
	if bar.Timeframe == "1s" || bar.Timeframe == "10s" || bar.Timeframe == "15s" || bar.Timeframe == "30s" || bar.Timeframe == "45s" || bar.Timeframe == "1m" {
		p.stats.FinalizedByInterval[bar.Timeframe]++
	}
}

func (p *Pipeline) SubminuteSnapshot() SubminuteSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	out := p.stats
	out.FinalizedByInterval = make(map[string]uint64, len(p.stats.FinalizedByInterval))
	for key, value := range p.stats.FinalizedByInterval {
		out.FinalizedByInterval[key] = value
	}
	out.IncompleteBuckets = make(map[string]uint64, len(p.subminute.incomplete))
	for key, value := range p.subminute.incomplete {
		out.IncompleteBuckets[key] = value
	}
	out.Integrity = p.integrity.snapshot()
	return out
}

// EnableCanonicalSecondRollups is retained for compatibility with existing
// startup callers. New already routes all supported subminute intervals
// through canonical 5s, including hidden source formation when necessary.
// This does not authorize omission of physical history writes.
func (p *Pipeline) EnableCanonicalSecondRollups() error {
	for _, tf := range p.direct {
		if (tf == "10s" || tf == "45s") && !p.hasCanonical5s {
			return errors.New("canonical second rollups require canonical 5s")
		}
	}
	kept := p.direct[:0]
	for _, tf := range p.direct {
		if tf == "10s" || tf == "45s" {
			p.subminuteDerived = append(p.subminuteDerived, tf)
			p.stats.Enabled = true
		} else {
			kept = append(kept, tf)
		}
	}
	p.direct = kept
	return nil
}

// EnableDerivedOnlyPersistence is for explicitly certified direct UTC feeds.
// Keep the live formation/publication intervals; only omit derived final
// disk writes from the agreed UTC boundary. Direct tick-based intervals and
// calendar lanes are deliberately excluded. Call before starting the pipeline.
func (p *Pipeline) EnableDerivedOnlyPersistence(from time.Time, allowed ...map[string]bool) error {
	if from.IsZero() || !from.Equal(from.UTC().Truncate(24*time.Hour)) || !p.hasCanonical5s {
		return errors.New("derived-only persistence requires a UTC day boundary and canonical 5s")
	}
	hasMinute := false
	for _, tf := range p.subminuteDerived {
		hasMinute = hasMinute || tf == "1m"
	}
	if !hasMinute {
		return errors.New("derived-only persistence requires canonical 1m")
	}
	p.derivedOnlyFrom = from.UTC()
	if len(allowed) > 0 {
		p.derivedOnlyIDs = make(map[string]bool, len(allowed[0]))
		for id, enabled := range allowed[0] {
			p.derivedOnlyIDs[id] = enabled
		}
	}
	return nil
}

func (p *Pipeline) omitDerivedFinal(bar domain.Bar) bool {
	if p.derivedOnlyFrom.IsZero() || bar.OpenTime.Before(p.derivedOnlyFrom) ||
		(p.derivedOnlyIDs != nil && !p.derivedOnlyIDs[bar.InstrumentID]) ||
		domain.ClassifyCandleStorage(bar) != domain.StorageDerivedCandidate {
		return false
	}
	// Only these intervals are currently formed from the canonical children
	// by this same pipeline. Retain corrections and degraded final evidence.
	return true
}

func (p *Pipeline) persistFinal(bar domain.Bar) error {
	if !bar.Final || p.history == nil || p.omitDerivedFinal(bar) {
		return nil
	}
	if async, ok := p.history.(AsyncHistoryWriter); ok {
		if err := async.AppendBarAsync(bar); err != nil {
			return fmt.Errorf("queue %s bar persistence: %w", bar.Timeframe, err)
		}
		return nil
	}
	if err := p.history.AppendBar(bar); err != nil {
		return fmt.Errorf("persist %s bar: %w", bar.Timeframe, err)
	}
	return nil
}
