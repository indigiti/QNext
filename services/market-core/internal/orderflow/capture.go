package orderflow

import (
	"math"
	"sort"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// Recent is a bounded best-effort capture. It never blocks feed ingestion
// behind an HTTP reader and does not claim complete or durable coverage.
type Recent struct {
	mu    sync.Mutex
	ticks []domain.Tick
	next  int
}

const RecentCapacity = 32768

func (r *Recent) Observe(t domain.Tick) {
	if t.Provider != "okx" || t.TradeID == "" || t.InstrumentID == "" ||
		t.SyntheticVersion != "" || t.TradeTime.IsZero() || !positive(t.Price) ||
		!positive(t.Quantity) || t.Quality != domain.QualityGood {
		return
	}
	if !r.mu.TryLock() {
		return
	}
	defer r.mu.Unlock()
	if len(r.ticks) < RecentCapacity {
		r.ticks = append(r.ticks, t)
		return
	}
	r.ticks[r.next] = t
	r.next = (r.next + 1) % RecentCapacity
}

type PriceRow struct {
	Price   float64 `json:"price"`
	Buy     float64 `json:"buy"`
	Sell    float64 `json:"sell"`
	Unknown float64 `json:"unknown"`
}

type Footprint struct {
	Time int64      `json:"time"`
	Rows []PriceRow `json:"rows"`
}

type Snapshot struct {
	Instrument string      `json:"instrument_id"`
	StepMS     int64       `json:"step_ms"`
	Coverage   string      `json:"coverage"`
	Bars       []Footprint `json:"bars"`
}

// Read groups exact observed prices, never distributes candle volume across
// price levels. No gap backfill is implied. Windows use UTC-aligned direct feeds.
func (r *Recent) Read(id string, from, to, step int64) Snapshot {
	out := Snapshot{Instrument: id, StepMS: step, Coverage: "CAPTURED_PARTIAL", Bars: []Footprint{}}
	if id == "" || from < 0 || to <= from || to-from > 3600000 || step < 5000 || (to-from)/step > 240 {
		return out
	}
	r.mu.Lock()
	ticks := make([]domain.Tick, 0)
	for _, t := range r.ticks {
		at := t.TradeTime.UnixMilli()
		if t.InstrumentID == id && at >= from && at < to {
			ticks = append(ticks, t)
		}
	}
	r.mu.Unlock()
	buckets := make(map[int64]map[float64]PriceRow)
	seen := make(map[string]bool)
	rows := 0
	for _, t := range ticks {
		if seen[t.TradeID] {
			continue
		}
		seen[t.TradeID] = true
		at := t.TradeTime.UnixMilli()
		key := at - at%step
		m := buckets[key]
		if m == nil {
			m = make(map[float64]PriceRow)
			buckets[key] = m
		}
		row, exists := m[t.Price]
		if !exists {
			rows++
			if rows > 8192 {
				out.Coverage = "UNAVAILABLE_LIMIT"
				return out
			}
		}
		row.Price = t.Price
		switch t.AggressorSide {
		case "BUY":
			row.Buy += t.Quantity
		case "SELL":
			row.Sell += t.Quantity
		default:
			row.Unknown += t.Quantity
		}
		if math.IsInf(row.Buy+row.Sell+row.Unknown, 0) {
			out.Coverage = "UNAVAILABLE_LIMIT"
			return out
		}
		m[t.Price] = row
	}
	for at, m := range buckets {
		bar := Footprint{Time: at, Rows: make([]PriceRow, 0, len(m))}
		for _, row := range m {
			bar.Rows = append(bar.Rows, row)
		}
		sort.Slice(bar.Rows, func(i, j int) bool { return bar.Rows[i].Price < bar.Rows[j].Price })
		out.Bars = append(out.Bars, bar)
	}
	sort.Slice(out.Bars, func(i, j int) bool { return out.Bars[i].Time < out.Bars[j].Time })
	return out
}
