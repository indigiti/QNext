// Package orderflow aggregates identified executions separately from canonical candles.
// It never interprets quotes, cumulative volume or synthetic prices as trades.
package orderflow

import (
	"errors"
	"math"
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

const (
	MaxTrades = 200000
	MaxRows   = 8192
)

type Row struct {
	PriceTick int64   `json:"price_tick"`
	Buy       float64 `json:"buy"`
	Sell      float64 `json:"sell"`
	Unknown   float64 `json:"unknown"`
}

func (r Row) Total() float64 { return r.Buy + r.Sell + r.Unknown }

type Profile struct {
	InstrumentID string
	Provider     string
	From         time.Time
	To           time.Time
	TickSize     float64
	Rows         []Row
	Total        float64
	KnownDelta   float64
	Unknown      float64
	POC          int64
	VAH          int64
	VAL          int64
}

// BuildProfile computes a deterministic bounded snapshot for one actual traded
// instrument, provider and half-open time window. Coverage is NOT certified by
// this function; callers must track missing executions and reconnect gaps.
// Unknown side contributes to total, never to known delta.
func BuildProfile(ticks []domain.Tick, instrumentID, provider string, from, to time.Time, tickSize, valueArea float64) (Profile, error) {
	out := Profile{InstrumentID: instrumentID, Provider: provider, From: from, To: to, TickSize: tickSize}
	if instrumentID == "" || provider == "" || from.IsZero() || !from.Before(to) ||
		!positive(tickSize) || !positive(valueArea) || valueArea > 1 || len(ticks) > MaxTrades {
		return Profile{}, errors.New("invalid or oversized profile request")
	}
	rows := make(map[int64]Row)
	seen := make(map[string]domain.Tick)
	for _, t := range ticks {
		if t.InstrumentID != instrumentID || t.Provider != provider ||
			t.TradeTime.Before(from) || !t.TradeTime.Before(to) {
			continue
		}
		if t.TradeID == "" || !positive(t.Price) || !positive(t.Quantity) ||
			(t.Quality != domain.QualityGood && t.Quality != domain.QualityRecovered) || t.SyntheticVersion != "" {
			return Profile{}, errors.New("invalid execution provenance")
		}
		if prior, ok := seen[t.TradeID]; ok {
			if prior.Price != t.Price || prior.Quantity != t.Quantity || prior.AggressorSide != t.AggressorSide || !prior.TradeTime.Equal(t.TradeTime) {
				return Profile{}, errors.New("conflicting duplicate trade")
			}
			continue
		}
		seen[t.TradeID] = t
		ratio := t.Price / tickSize
		if !positive(ratio) || ratio > 1e12 || math.Abs(ratio-math.Round(ratio)) > 1e-6 {
			return Profile{}, errors.New("execution not aligned to tick size")
		}
		key := int64(math.Round(ratio))
		r := rows[key]
		r.PriceTick = key
		switch t.AggressorSide {
		case "BUY":
			r.Buy += t.Quantity
		case "SELL":
			r.Sell += t.Quantity
		default:
			r.Unknown += t.Quantity
		}
		if !positive(r.Total()) {
			return Profile{}, errors.New("volume overflow")
		}
		rows[key] = r
		if len(rows) > MaxRows {
			return Profile{}, errors.New("profile row limit exceeded")
		}
	}
	for _, row := range rows {
		out.Rows = append(out.Rows, row)
	}
	sort.Slice(out.Rows, func(i, j int) bool { return out.Rows[i].PriceTick < out.Rows[j].PriceTick })
	if len(out.Rows) == 0 {
		return out, nil
	}
	poc := 0
	for i, row := range out.Rows {
		out.Total += row.Total()
		out.KnownDelta += row.Buy - row.Sell
		out.Unknown += row.Unknown
		if row.Total() > out.Rows[poc].Total() {
			poc = i
		}
	}
	if !positive(out.Total) {
		return Profile{}, errors.New("profile volume overflow")
	}
	lo, hi := poc, poc
	sum := out.Rows[poc].Total()
	for sum < valueArea*out.Total && (lo > 0 || hi < len(out.Rows)-1) {
		if lo > 0 && (hi == len(out.Rows)-1 || out.Rows[lo-1].Total() >= out.Rows[hi+1].Total()) {
			lo--
			sum += out.Rows[lo].Total()
		} else {
			hi++
			sum += out.Rows[hi].Total()
		}
	}
	out.POC, out.VAL, out.VAH = out.Rows[poc].PriceTick, out.Rows[lo].PriceTick, out.Rows[hi].PriceTick
	return out, nil
}

func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
