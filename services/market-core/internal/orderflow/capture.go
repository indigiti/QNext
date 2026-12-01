package orderflow

import (
	"math"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// Recent is bounded best-effort capture. A slow reader never stalls market
// ingestion. Coverage is explicitly partial, even on an uninterrupted stream.
type Recent struct {
	mu        sync.Mutex
	ticks     []observation
	next      int
	proxy     []observation
	proxyNext int
	accepted  atomic.Uint64
	dropped   atomic.Uint64
	evicted   atomic.Uint64
}

type observation struct {
	instrument string
	source     string
	id         string
	at         int64
	price      float64
	quantity   float64
	side       string
}

const RecentCapacity = 32768

func (r *Recent) append(o observation, proxy bool) {
	if !r.mu.TryLock() {
		r.dropped.Add(1)
		return
	}
	defer r.mu.Unlock()
	rows, next := &r.ticks, &r.next
	if proxy {
		rows, next = &r.proxy, &r.proxyNext
	}
	if len(*rows) < RecentCapacity {
		*rows = append(*rows, o)
	} else {
		(*rows)[*next] = o
		*next = (*next + 1) % RecentCapacity
		r.evicted.Add(1)
	}
	r.accepted.Add(1)
}

func (r *Recent) Observe(t domain.Tick) {
	if t.Provider != "okx" || t.TradeID == "" || t.InstrumentID == "" ||
		t.SyntheticVersion != "" || t.TradeTime.IsZero() || !positive(t.Price) ||
		!positive(t.Quantity) || t.Quality != domain.QualityGood {
		return
	}
	r.append(observation{t.InstrumentID, t.InstrumentID, t.TradeID,
		t.TradeTime.UnixMilli(), t.Price, t.Quantity, t.AggressorSide}, false)
}

// ObserveProxy is fed only by the successful existing futures-volume ledger
// write. Cumulative volume deltas may span multiple executions, so source LTP
// attribution is ESTIMATED and all aggressor sides remain unknown.
func (r *Recent) ObserveProxy(source, routed domain.Tick) {
	if source.Provider != "upstox" || routed.Provider != "upstox-futures-proxy" ||
		source.InstrumentID == "" || routed.InstrumentID == "" || source.InstrumentID == routed.InstrumentID ||
		source.EventTime.IsZero() || !source.EventTime.Equal(routed.EventTime) ||
		!positive(source.Price) || !positive(routed.Quantity) || source.SyntheticVersion != "" ||
		source.Quality != domain.QualityGood {
		return
	}
	// No native trade ID exists for an Upstox volume observation.
	r.append(observation{routed.InstrumentID, source.InstrumentID, "",
		source.EventTime.UnixMilli(), source.Price, routed.Quantity, "UNKNOWN"}, true)
}

func (r *Recent) Stats() map[string]uint64 {
	return map[string]uint64{
		"accepted": r.accepted.Load(), "dropped": r.dropped.Load(),
		"evicted": r.evicted.Load(), "capacity_per_lane": RecentCapacity,
	}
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
	Source     string      `json:"source_id,omitempty"`
	StepMS     int64       `json:"step_ms"`
	Coverage   string      `json:"coverage"`
	Bars       []Footprint `json:"bars"`
}

func (r *Recent) Read(id string, from, to, step int64) Snapshot {
	return r.read(id, from, to, step, false)
}

func (r *Recent) ReadProxy(id string, from, to, step int64) Snapshot {
	return r.read(id, from, to, step, true)
}

// A single bounded aggregation kernel serves native and reference data.
// The query's aligned start preserves exchange-specific bar anchors. Reference
// quantities from different futures contracts must never share a price axis.
func (r *Recent) read(id string, from, to, step int64, proxy bool) Snapshot {
	out := Snapshot{Instrument: id, StepMS: step, Coverage: "CAPTURED_PARTIAL", Bars: []Footprint{}}
	if proxy {
		out.Coverage = "FUTURES_PROXY_ESTIMATED"
	}
	if id == "" || from < 0 || to <= from || to-from > 3600000 || step < 5000 || (to-from)/step > 240 {
		return out
	}
	r.mu.Lock()
	source := r.ticks
	if proxy {
		source = r.proxy
	}
	ticks := make([]observation, 0)
	for _, t := range source {
		if t.instrument == id && t.at >= from && t.at < to {
			ticks = append(ticks, t)
		}
	}
	r.mu.Unlock()
	buckets := make(map[int64]map[float64]PriceRow)
	seen := make(map[string]bool)
	rows := 0
	for _, t := range ticks {
		if out.Source == "" {
			out.Source = t.source
		} else if out.Source != t.source {
			out.Coverage = "UNAVAILABLE_ROLLOVER"
			return out
		}
		if t.id != "" {
			if seen[t.id] {
				continue
			}
			seen[t.id] = true
		}
		key := from + (t.at-from)/step*step
		m := buckets[key]
		if m == nil {
			m = make(map[float64]PriceRow)
			buckets[key] = m
		}
		row, exists := m[t.price]
		if !exists {
			rows++
			if rows > 8192 {
				out.Coverage = "UNAVAILABLE_LIMIT"
				return out
			}
		}
		row.Price = t.price
		switch t.side {
		case "BUY":
			row.Buy += t.quantity
		case "SELL":
			row.Sell += t.quantity
		default:
			row.Unknown += t.quantity
		}
		if math.IsInf(row.Buy+row.Sell+row.Unknown, 0) {
			out.Coverage = "UNAVAILABLE_LIMIT"
			return out
		}
		m[t.price] = row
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
