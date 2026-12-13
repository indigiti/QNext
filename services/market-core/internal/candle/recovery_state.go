package candle

import (
	"errors"
	"strings"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// PriceRecoveryState is only for a private, single-instrument recovery
// engine. Volume overlays remain separately authoritative and are replayed
// from the durable volume ledger.
type PriceRecoveryState struct {
	Version string
	Bars    map[string]domain.Bar
	Expiry  []string
}

func (e *Engine) CapturePriceRecoveryState(id string) (PriceRecoveryState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	state := PriceRecoveryState{Version: e.version, Bars: make(map[string]domain.Bar, len(e.bars))}
	if len(e.pendingVolume) != 0 || len(e.utcInstruments) != 0 || len(e.instrumentVersions) != 0 || len(e.bars) > 24 {
		return PriceRecoveryState{}, errors.New("unsupported price recovery state")
	}
	for key, bar := range e.bars {
		if bar.InstrumentID != id || key != id+"|"+bar.Timeframe || bar.Volume != 0 {
			return PriceRecoveryState{}, errors.New("invalid recovery candle authority")
		}
		state.Bars[key] = bar
	}
	e.expirySessions.Range(func(key, _ any) bool {
		if value, ok := key.(string); ok && strings.HasPrefix(value, id+"|") {
			state.Expiry = append(state.Expiry, value)
		}
		return true
	})
	return state, nil
}

func (e *Engine) RestorePriceRecoveryState(id string, state PriceRecoveryState) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if state.Version != e.version || len(e.bars) != 0 || len(e.pendingVolume) != 0 ||
		len(e.utcInstruments) != 0 || len(e.instrumentVersions) != 0 || len(state.Bars) > 24 || len(state.Expiry) > 2 {
		return errors.New("incompatible recovery candle state")
	}
	for key, bar := range state.Bars {
		if bar.InstrumentID != id || key != id+"|"+bar.Timeframe || ValidateTimeframe(bar.Timeframe) != nil ||
			bar.OpenTime.IsZero() || !bar.CloseTime.After(bar.OpenTime) || bar.Volume != 0 {
			return errors.New("invalid checkpoint candle")
		}
	}
	for _, key := range state.Expiry {
		if !strings.HasPrefix(key, id+"|") || len(key) != len(id)+11 {
			return errors.New("invalid checkpoint expiry")
		}
	}
	for key, bar := range state.Bars {
		e.bars[key] = bar
	}
	for _, key := range state.Expiry {
		e.expirySessions.Store(key, true)
	}
	return nil
}
