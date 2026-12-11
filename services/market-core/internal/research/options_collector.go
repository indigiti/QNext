package research

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

const OptionSnapshotSchema = "QNEXT.RESEARCH.OPTION_SNAPSHOT/1"

type OptionSnapshot struct {
	Schema            string         `json:"schema"`
	Interval          string         `json:"interval"`
	SnapshotAtMS      int64          `json:"snapshot_at_ms"`
	SourceCurrentTSMS int64          `json:"source_current_ts_ms"`
	Provider          string         `json:"provider"`
	ProviderKey       string         `json:"provider_key"`
	Underlying        string         `json:"underlying"`
	UnderlyingKey     string         `json:"underlying_key"`
	UnderlyingPrice   float64        `json:"underlying_price"`
	Expiry            string         `json:"expiry"`
	Strike            float64        `json:"strike"`
	Side              string         `json:"side"`
	TradingSymbol     string         `json:"trading_symbol,omitempty"`
	LTP               float64        `json:"ltp,omitempty"`
	LTTMS             int64          `json:"ltt_ms,omitempty"`
	LTQ               int64          `json:"ltq,omitempty"`
	ClosePrice        float64        `json:"close_price,omitempty"`
	Bid               float64        `json:"bid,omitempty"`
	BidQty            int64          `json:"bid_qty,omitempty"`
	Ask               float64        `json:"ask,omitempty"`
	AskQty            int64          `json:"ask_qty,omitempty"`
	Depth             []upstox.Quote `json:"depth,omitempty"`
	Mid               float64        `json:"mid,omitempty"`
	Spread            float64        `json:"spread,omitempty"`
	MicroPrice        float64        `json:"microprice,omitempty"`
	DepthImbalance    float64        `json:"depth_imbalance,omitempty"`
	Volume            int64          `json:"volume,omitempty"`
	OI                float64        `json:"oi,omitempty"`
	IV                float64        `json:"iv,omitempty"`
	Delta             float64        `json:"delta,omitempty"`
	Gamma             float64        `json:"gamma,omitempty"`
	Theta             float64        `json:"theta,omitempty"`
	Vega              float64        `json:"vega,omitempty"`
	Rho               float64        `json:"rho,omitempty"`
	ATP               float64        `json:"atp,omitempty"`
	TotalBidQty       float64        `json:"total_bid_qty,omitempty"`
	TotalAskQty       float64        `json:"total_ask_qty,omitempty"`
}

type OptionsCollector struct {
	store     *JSONLStore
	ownsStore bool
	mu        sync.Mutex

	spot          float64
	state         map[string]OptionSnapshot
	sortedKeys    []string
	intervals     []time.Duration
	buckets       map[time.Duration]time.Time
	lastSource    int64
	closed        bool
	encodeScratch bytes.Buffer
}

func NewOptionsCollector(root string) (*OptionsCollector, error) {
	store, err := NewJSONLStore(root)
	if err != nil {
		return nil, err
	}
	collector, err := newOptionsCollector(store, true)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	return collector, nil
}

func NewOptionsCollectorWithStore(store *JSONLStore) (*OptionsCollector, error) {
	return newOptionsCollector(store, false)
}

// OptionSnapshotIntervals controls only option research persistence. The
// live option state and the independent SYN+ journal are never throttled.
func OptionSnapshotIntervals() []time.Duration {
	switch strings.TrimSpace(os.Getenv("QNEXT_RESEARCH_OPTION_SNAPSHOT_INTERVALS")) {
	case "off":
		return nil
	case "15s":
		return []time.Duration{15 * time.Second}
	}
	// Preserve full capture for unset or unknown configurations.
	return []time.Duration{time.Second, 15 * time.Second}
}

func newOptionsCollector(store *JSONLStore, ownsStore bool) (*OptionsCollector, error) {
	if store == nil {
		return nil, errors.New("research storage is required")
	}
	return &OptionsCollector{
		store:     store,
		ownsStore: ownsStore,
		state:     make(map[string]OptionSnapshot),
		intervals: OptionSnapshotIntervals(),
		buckets:   make(map[time.Duration]time.Time),
	}, nil
}

// Observe is retained for direct/test callers. Production uses one shared
// ResearchStateHub so rich feed normalization is performed only once.
func (c *OptionsCollector) Observe(envelope upstox.DecodedEnvelope, plan upstox.ResearchPlan) error {
	return NewResearchStateHub(c).Observe(envelope, plan)
}

func (c *OptionsCollector) ObserveState(update ResearchStateUpdate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("research collector is closed")
	}

	// OFF avoids both snapshot encoding and maintaining a duplicate option state.
	// The shared hub and independent SYN+ consumer still receive every update.
	if len(c.intervals) == 0 {
		return nil
	}

	if err := c.rollBuckets(update.SourceTime); err != nil {
		return err
	}
	c.lastSource = update.SourceMS

	for key := range c.state {
		if _, selected := update.Plan.Contracts[key]; !selected {
			delete(c.state, key)
			c.sortedKeys = nil
		}
	}

	if update.SpotUpdated && update.Spot > 0 {
		c.spot = update.Spot
	}

	for providerKey, entry := range update.Updates {
		contract, selected := update.Plan.Contracts[providerKey]
		if !selected {
			continue
		}
		snapshot, exists := c.state[providerKey]
		if !exists {
			c.sortedKeys = nil
		}
		snapshot.Schema = OptionSnapshotSchema
		snapshot.Provider = upstox.ProviderName
		snapshot.ProviderKey = providerKey
		snapshot.Underlying = contract.UnderlyingSymbol
		snapshot.UnderlyingKey = update.Plan.UnderlyingKey
		snapshot.UnderlyingPrice = c.spot
		snapshot.Expiry = contract.Expiry
		snapshot.Strike = contract.StrikePrice
		snapshot.Side = normalizeSide(contract.InstrumentType)
		snapshot.TradingSymbol = contract.TradingSymbol
		snapshot.SourceCurrentTSMS = update.SourceMS
		applyMarketState(&snapshot, entry.State)
		c.state[providerKey] = snapshot
	}
	return nil
}

// ResetLiveState drops incomplete option snapshots rather than flushing
// a stale basket across a research restart.
func (c *OptionsCollector) ResetLiveState() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.state)
	c.sortedKeys = nil
	c.spot = 0
	c.lastSource = 0
	for interval := range c.buckets {
		c.buckets[interval] = time.Time{}
	}
}

func (c *OptionsCollector) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true

	var result error
	for _, interval := range c.intervals {
		bucket := c.buckets[interval]
		if bucket.IsZero() || len(c.state) == 0 {
			continue
		}
		if err := c.flush(interval, bucket.Add(interval)); err != nil {
			result = errors.Join(result, err)
		}
	}
	c.mu.Unlock()

	if c.ownsStore {
		result = errors.Join(result, c.store.Close())
	}
	return result
}

func (c *OptionsCollector) rollBuckets(sourceTime time.Time) error {
	for _, interval := range c.intervals {
		bucket := sourceTime.Truncate(interval)
		previous := c.buckets[interval]
		if previous.IsZero() {
			c.buckets[interval] = bucket
			continue
		}
		if !bucket.After(previous) {
			continue
		}
		if len(c.state) > 0 {
			if err := c.flush(interval, previous.Add(interval)); err != nil {
				return err
			}
		}
		c.buckets[interval] = bucket
	}
	return nil
}

func (c *OptionsCollector) flush(interval time.Duration, snapshotAt time.Time) error {
	if len(c.state) == 0 {
		return nil
	}
	if c.sortedKeys == nil {
		c.sortedKeys = make([]string, 0, len(c.state))
		for key := range c.state {
			c.sortedKeys = append(c.sortedKeys, key)
		}
		sort.Strings(c.sortedKeys)
	}

	label := intervalLabel(interval)
	atMS := snapshotAt.UnixMilli()
	buffer := &c.encodeScratch
	buffer.Reset()
	defer releaseResearchBuffer(buffer)
	encoder := json.NewEncoder(buffer)
	for _, key := range c.sortedKeys {
		snapshot := c.state[key]
		snapshot.Schema = OptionSnapshotSchema
		snapshot.Interval = label
		snapshot.SnapshotAtMS = atMS
		// Spot is shared by all option snapshots in this bucket. Materialize
		// it only when encoding instead of rewriting the chain on every tick.
		snapshot.UnderlyingPrice = c.spot
		if snapshot.SourceCurrentTSMS == 0 {
			snapshot.SourceCurrentTSMS = c.lastSource
		}
		if err := encoder.Encode(snapshot); err != nil {
			return err
		}
	}

	path := filepath.Join(
		"research",
		"options",
		label,
		snapshotAt.Format("2006"),
		snapshotAt.Format("01"),
		snapshotAt.Format("2006-01-02")+".jsonl",
	)
	return c.store.Append(path, buffer.Bytes())
}

func applyMarketState(snapshot *OptionSnapshot, state upstox.MarketState) {
	if state.LTPC != nil {
		snapshot.LTP = state.LTPC.LTP
		snapshot.ClosePrice = state.LTPC.CP
		if value, err := strconv.ParseInt(state.LTPC.LTT, 10, 64); err == nil {
			snapshot.LTTMS = value
		}
		if value, err := strconv.ParseInt(state.LTPC.LTQ, 10, 64); err == nil {
			snapshot.LTQ = value
		}
	}
	if state.Depth != nil {
		snapshot.Depth = append(snapshot.Depth[:0], state.Depth...)
	} else {
		snapshot.Depth = nil
		snapshot.Bid = 0
		snapshot.BidQty = 0
		snapshot.Ask = 0
		snapshot.AskQty = 0
		snapshot.Mid = 0
		snapshot.Spread = 0
		snapshot.MicroPrice = 0
		snapshot.DepthImbalance = 0
	}
	if len(snapshot.Depth) > 0 {
		top := snapshot.Depth[0]
		snapshot.Bid = top.BidP
		snapshot.BidQty = top.BidQ
		snapshot.Ask = top.AskP
		snapshot.AskQty = top.AskQ
		if top.BidP > 0 && top.AskP > 0 {
			snapshot.Mid = (top.BidP + top.AskP) / 2
			snapshot.Spread = top.AskP - top.BidP
		}
		qty := top.BidQ + top.AskQ
		if qty > 0 && top.BidP > 0 && top.AskP > 0 {
			snapshot.MicroPrice = (top.AskP*float64(top.BidQ) + top.BidP*float64(top.AskQ)) / float64(qty)
		}
		var bidDepth, askDepth int64
		for _, quote := range snapshot.Depth {
			bidDepth += quote.BidQ
			askDepth += quote.AskQ
		}
		if bidDepth+askDepth > 0 {
			snapshot.DepthImbalance = float64(bidDepth-askDepth) / float64(bidDepth+askDepth)
		}
	}
	snapshot.Volume = state.VTT
	snapshot.OI = state.OI
	snapshot.IV = state.IV
	snapshot.ATP = state.ATP
	snapshot.TotalBidQty = state.TBQ
	snapshot.TotalAskQty = state.TSQ
	if state.OptionGreeks != nil {
		snapshot.Delta = state.OptionGreeks.Delta
		snapshot.Gamma = state.OptionGreeks.Gamma
		snapshot.Theta = state.OptionGreeks.Theta
		snapshot.Vega = state.OptionGreeks.Vega
		snapshot.Rho = state.OptionGreeks.Rho
	}
}

func normalizeSide(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "CE", "CALL":
		return "CALL"
	case "PE", "PUT":
		return "PUT"
	default:
		return strings.ToUpper(strings.TrimSpace(raw))
	}
}

func intervalLabel(interval time.Duration) string {
	if interval == time.Second {
		return "1s"
	}
	if interval == 15*time.Second {
		return "15s"
	}
	return interval.String()
}
