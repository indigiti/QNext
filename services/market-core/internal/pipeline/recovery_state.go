package pipeline

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type recoveryMinuteState struct {
	Open                 time.Time
	Close                time.Time
	Expected             int
	Minutes              map[int64]domain.Bar
	Count                int
	Finals               int
	ProxyMinutes         int
	FirstKey             int64
	LastKey              int64
	First                domain.Bar
	Last                 domain.Bar
	High                 float64
	Low                  float64
	Volume               float64
	Recovered            bool
	Quality              domain.Quality
	TerminalFinalEmitted bool
}

type recoverySecondState struct {
	Open                 time.Time
	Close                time.Time
	Expected             int
	Children             map[int64]domain.Bar
	Finals               int
	TerminalFinalEmitted bool
}

type recoveryState struct {
	Candle     candle.PriceRecoveryState
	Direct     []string
	Subminute  []string
	Derived    []string
	Minutes    map[string]recoveryMinuteState
	Seconds    map[string]recoverySecondState
	LastTicks  map[string]domain.Tick
	Stats      SubminuteSnapshot
	Incomplete map[string]uint64
}

// MarshalPriceRecoveryState captures exact active recurrence state, including
// the minute summary rather than re-summing its floating-point values.
// The caller owns a private price-only pipeline, never the live writer.
func (p *Pipeline) MarshalPriceRecoveryState(id string) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.history != nil || len(p.lastTicks) > 1 || len(p.rollups.states) > 24 || len(p.subminute.states) > 24 {
		return nil, errors.New("unsupported recovery pipeline")
	}
	cs, err := p.candles.CapturePriceRecoveryState(id)
	if err != nil {
		return nil, err
	}
	state := recoveryState{Candle: cs, Direct: p.direct, Subminute: p.subminuteDerived, Derived: p.derived,
		Minutes: make(map[string]recoveryMinuteState), Seconds: make(map[string]recoverySecondState),
		LastTicks: p.lastTicks, Stats: p.stats, Incomplete: p.subminute.incomplete}
	state.Stats.Integrity = p.integrity.snapshot()
	for key, value := range p.rollups.states {
		state.Minutes[key] = recoveryMinuteState{Open: value.open, Close: value.close, Expected: value.expected, Minutes: value.minutes, Count: value.count, Finals: value.finals, ProxyMinutes: value.proxyMinutes, FirstKey: value.firstKey, LastKey: value.lastKey, First: value.first, Last: value.last, High: value.high, Low: value.low, Volume: value.volume, Recovered: value.recovered, Quality: value.quality, TerminalFinalEmitted: value.terminalFinalEmitted}
	}
	for key, value := range p.subminute.states {
		state.Seconds[key] = recoverySecondState{Open: value.open, Close: value.close, Expected: value.expected, Children: value.children, Finals: value.finals, TerminalFinalEmitted: value.terminalFinalEmitted}
	}
	return json.Marshal(state)
}

// RestorePriceRecoveryState is only for a newly constructed private pipeline.
// Callers discard the whole candidate on any validation failure.
func (p *Pipeline) RestorePriceRecoveryState(id string, raw []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var state recoveryState
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	if p.history != nil || len(p.lastTicks) != 0 || len(p.rollups.states) != 0 || len(p.subminute.states) != 0 ||
		!slices.Equal(p.direct, state.Direct) || !slices.Equal(p.subminuteDerived, state.Subminute) ||
		!slices.Equal(p.derived, state.Derived) || len(state.LastTicks) > 1 ||
		len(state.Minutes) > len(p.derived) || len(state.Seconds) > len(p.subminuteDerived) ||
		state.Stats.FinalizedByInterval == nil || state.Incomplete == nil ||
		state.Stats.Integrity.Counts == nil || state.Stats.Integrity.Latest == nil {
		return errors.New("incompatible recovery pipeline state")
	}
	for key, tick := range state.LastTicks {
		if key != id || tick.InstrumentID != id || tick.EventTime.IsZero() || tick.Quantity != 0 {
			return errors.New("invalid checkpoint tick")
		}
	}
	validLane := func(key string, frames []string) bool {
		tf, ok := strings.CutPrefix(key, id+"|")
		return ok && slices.Contains(frames, tf)
	}
	validChildren := func(children map[int64]domain.Bar, tf string, limit int) bool {
		if children == nil || len(children) > limit {
			return false
		}
		for key, bar := range children {
			if bar.InstrumentID != id || bar.Timeframe != tf || bar.OpenTime.UnixMilli() != key || bar.Volume != 0 {
				return false
			}
		}
		return true
	}
	for key, value := range state.Minutes {
		if !validLane(key, p.derived) || value.Expected < 1 || value.Expected > 1440 ||
			value.Count != len(value.Minutes) || !validChildren(value.Minutes, "1m", value.Expected) ||
			value.Finals < 0 || value.Finals > value.Count || value.Volume != 0 || value.ProxyMinutes != 0 ||
			!value.Close.After(value.Open) {
			return errors.New("invalid checkpoint minute rollup")
		}
	}
	for key, value := range state.Seconds {
		if !validLane(key, p.subminuteDerived) || value.Expected < 1 || value.Expected > 12 ||
			!validChildren(value.Children, "5s", value.Expected) || value.Finals < 0 ||
			value.Finals > len(value.Children) || !value.Close.After(value.Open) {
			return errors.New("invalid checkpoint second rollup")
		}
	}
	if err := p.candles.RestorePriceRecoveryState(id, state.Candle); err != nil {
		return err
	}
	for key, value := range state.Minutes {
		p.rollups.states[key] = &rollupState{open: value.Open, close: value.Close, expected: value.Expected, minutes: value.Minutes, count: value.Count, finals: value.Finals, proxyMinutes: value.ProxyMinutes, firstKey: value.FirstKey, lastKey: value.LastKey, first: value.First, last: value.Last, high: value.High, low: value.Low, volume: value.Volume, recovered: value.Recovered, quality: value.Quality, terminalFinalEmitted: value.TerminalFinalEmitted}
	}
	for key, value := range state.Seconds {
		p.subminute.states[key] = &subminuteState{open: value.Open, close: value.Close, expected: value.Expected, children: value.Children, finals: value.Finals, terminalFinalEmitted: value.TerminalFinalEmitted}
	}
	p.lastTicks = state.LastTicks
	p.stats = state.Stats
	p.integrity.counts = state.Stats.Integrity.Counts
	p.integrity.latest = state.Stats.Integrity.Latest
	p.subminute.incomplete = state.Incomplete
	return nil
}
