package research

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

const SynPlusSnapshotSchema = "QNEXT.RESEARCH.SYNTHETIC_SNAPSHOT/1"

type SynPlusConfig struct {
	InstrumentID           string
	Version                string
	MinimumValidCandidates int
	MaxLegAge              time.Duration
	MaxLegTimeSkew         time.Duration
	ChartTimeframes        []string
	OnSnapshot             func(SynPlusSnapshot)
	OnChartError           func(error)
}

type SynPlusCandidate struct {
	Strike          float64 `json:"strike"`
	CallPrice       float64 `json:"call_price,omitempty"`
	PutPrice        float64 `json:"put_price,omitempty"`
	CallPriceSource string  `json:"call_price_source,omitempty"`
	PutPriceSource  string  `json:"put_price_source,omitempty"`
	Value           float64 `json:"value,omitempty"`
	Accepted        bool    `json:"accepted"`
	RejectionReason string  `json:"rejection_reason,omitempty"`
}

type SynPlusSnapshot struct {
	Schema                  string             `json:"schema"`
	InstrumentID            string             `json:"instrument_id"`
	Version                 string             `json:"version"`
	SnapshotAtMS            int64              `json:"snapshot_at_ms"`
	SourceCurrentTSMS       int64              `json:"source_current_ts_ms"`
	Expiry                  string             `json:"expiry"`
	ATM                     float64            `json:"atm"`
	Spot                    float64            `json:"spot"`
	Value                   float64            `json:"value,omitempty"`
	BasisToSpot             float64            `json:"basis_to_spot,omitempty"`
	Quality                 string             `json:"quality"`
	ValidCandidates         int                `json:"valid_candidates"`
	RejectedCandidates      int                `json:"rejected_candidates"`
	MicropriceLegs          int                `json:"microprice_legs"`
	MidLegs                 int                `json:"mid_legs"`
	LTPLegs                 int                `json:"ltp_legs"`
	MedianAbsoluteDeviation float64            `json:"median_absolute_deviation,omitempty"`
	Candidates              []SynPlusCandidate `json:"candidates,omitempty"`
}

type synPlusLeg struct {
	state     upstox.MarketState
	updatedAt time.Time
}

type SynPlusCollector struct {
	store     *JSONLStore
	ownsStore bool
	cfg       SynPlusConfig
	chart     *pipeline.Pipeline

	mu                    sync.Mutex
	legs                  map[string]synPlusLeg
	spot                  float64
	lastBucket            time.Time
	lastSource            int64
	chartSequence         uint64
	chartFinalizedThrough time.Time
	closed                bool
}

func NewSynPlusCollector(root string, cfg SynPlusConfig) (*SynPlusCollector, error) {
	store, err := NewJSONLStore(root)
	if err != nil {
		return nil, err
	}
	collector, err := newSynPlusCollector(store, true, cfg)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	return collector, nil
}

func NewSynPlusCollectorWithStore(store *JSONLStore, cfg SynPlusConfig) (*SynPlusCollector, error) {
	return newSynPlusCollector(store, false, cfg)
}

func newSynPlusCollector(store *JSONLStore, ownsStore bool, cfg SynPlusConfig) (*SynPlusCollector, error) {
	if store == nil {
		return nil, errors.New("SYN+ storage is required")
	}
	if strings.TrimSpace(cfg.InstrumentID) == "" {
		return nil, errors.New("SYN+ instrument id is required")
	}
	if strings.TrimSpace(cfg.Version) == "" {
		return nil, errors.New("SYN+ version is required")
	}
	if cfg.MinimumValidCandidates <= 0 {
		cfg.MinimumValidCandidates = 3
	}
	if cfg.MaxLegAge <= 0 {
		cfg.MaxLegAge = 2 * time.Second
	}
	if cfg.MaxLegTimeSkew <= 0 {
		cfg.MaxLegTimeSkew = time.Second
	}

	var chart *pipeline.Pipeline
	if len(cfg.ChartTimeframes) > 0 {
		var err error
		chart, err = pipeline.New(
			candle.New("candle-v2-session-aligned-shadow"),
			history.New(store.root),
			cfg.ChartTimeframes,
		)
		if err != nil {
			return nil, fmt.Errorf("create SYN+ chart pipeline: %w", err)
		}
	}

	return &SynPlusCollector{
		store:     store,
		ownsStore: ownsStore,
		cfg:       cfg,
		chart:     chart,
		legs:      make(map[string]synPlusLeg),
	}, nil
}

// Observe is retained for direct/test callers. Production uses one shared
// ResearchStateHub so rich feed normalization is performed only once.
func (c *SynPlusCollector) Observe(envelope upstox.DecodedEnvelope, plan upstox.ResearchPlan) error {
	return NewResearchStateHub(c).Observe(envelope, plan)
}

func (c *SynPlusCollector) ObserveState(update ResearchStateUpdate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("SYN+ collector is closed")
	}

	// Reconnects can replay an older envelope. Never overwrite fresher legs
	// or move the evaluation clock backwards.
	if update.SourceMS < c.lastSource {
		return nil
	}
	plan := update.Plan
	for key := range c.legs {
		contract, selected := plan.Contracts[key]
		if !selected || contract.Expiry != plan.CurrentExpiry {
			delete(c.legs, key)
		}
	}

	bucket := update.SourceTime.Truncate(time.Second)
	if c.lastBucket.IsZero() {
		c.lastBucket = bucket
	} else if bucket.After(c.lastBucket) {
		snapshot := c.evaluate(plan, c.lastBucket.Add(time.Second), c.lastSource)
		if err := c.persist(snapshot); err != nil {
			return err
		}
		c.lastBucket = bucket
	}

	if update.SpotUpdated && update.Spot > 0 {
		c.spot = update.Spot
	}
	for key, entry := range update.Updates {
		contract, selected := plan.Contracts[key]
		if !selected || contract.Expiry != plan.CurrentExpiry {
			continue
		}
		c.legs[key] = synPlusLeg{state: entry.State, updatedAt: entry.UpdatedAt}
	}
	c.lastSource = update.SourceMS
	return nil
}

// AdvanceChartClock finalizes observed canonical bars even when the research
// stream goes silent or subsequently produces only degraded snapshots.
// The caller supplies a delayed event-time watermark; no carry is permitted
// without an independent SYN+ health proof.
func (c *SynPlusCollector) AdvanceChartClock(watermark time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.chart == nil {
		return nil
	}
	bars, err := c.chart.AdvanceClock(watermark, func(string, domain.Tick, time.Time) bool { return false })
	if err != nil {
		return err
	}
	for _, bar := range bars {
		if bar.Final && bar.Timeframe == "5s" && bar.CloseTime.After(c.chartFinalizedThrough) {
			c.chartFinalizedThrough = bar.CloseTime
		}
	}
	return nil
}

func (c *SynPlusCollector) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	if c.ownsStore {
		return c.store.Close()
	}
	return nil
}

func (c *SynPlusCollector) evaluate(plan upstox.ResearchPlan, at time.Time, sourceMS int64) SynPlusSnapshot {
	spot := c.spot
	if spot <= 0 {
		spot = plan.Spot
	}
	snapshot := SynPlusSnapshot{
		Schema:            SynPlusSnapshotSchema,
		InstrumentID:      c.cfg.InstrumentID,
		Version:           c.cfg.Version,
		SnapshotAtMS:      at.UnixMilli(),
		SourceCurrentTSMS: sourceMS,
		Expiry:            plan.CurrentExpiry,
		ATM:               plan.ATM,
		Spot:              spot,
		Quality:           "DEGRADED",
	}

	type pair struct {
		callKey string
		putKey  string
	}
	pairs := make(map[float64]pair)
	for key, contract := range plan.Contracts {
		if contract.Expiry != plan.CurrentExpiry {
			continue
		}
		entry := pairs[contract.StrikePrice]
		switch strings.ToUpper(strings.TrimSpace(contract.InstrumentType)) {
		case "CE", "CALL":
			entry.callKey = key
		case "PE", "PUT":
			entry.putKey = key
		}
		pairs[contract.StrikePrice] = entry
	}

	strikes := make([]float64, 0, len(pairs))
	for strike := range pairs {
		strikes = append(strikes, strike)
	}
	sort.Float64s(strikes)
	values := make([]float64, 0, len(strikes))
	if len(strikes) > 0 {
		snapshot.Candidates = make([]SynPlusCandidate, 0, len(strikes))
	}

	for _, strike := range strikes {
		entry := pairs[strike]
		candidate := SynPlusCandidate{Strike: strike}
		call, callOK := c.legs[entry.callKey]
		put, putOK := c.legs[entry.putKey]
		switch {
		case entry.callKey == "" || entry.putKey == "" || !callOK || !putOK:
			candidate.RejectionReason = "MISSING_LEG"
		case at.Sub(call.updatedAt) > c.cfg.MaxLegAge || at.Sub(put.updatedAt) > c.cfg.MaxLegAge:
			candidate.RejectionReason = "STALE_LEG"
		case absDuration(call.updatedAt.Sub(put.updatedAt)) > c.cfg.MaxLegTimeSkew:
			candidate.RejectionReason = "LEG_TIME_SKEW"
		default:
			callPrice, callSource, okCall := synPlusFairPrice(call.state)
			putPrice, putSource, okPut := synPlusFairPrice(put.state)
			if !okCall || !okPut {
				candidate.RejectionReason = "NO_FAIR_PRICE"
				break
			}
			candidate.Accepted = true
			candidate.CallPrice = callPrice
			candidate.PutPrice = putPrice
			candidate.CallPriceSource = callSource
			candidate.PutPriceSource = putSource
			candidate.Value = strike + callPrice - putPrice
			values = append(values, candidate.Value)
			countPriceSource(&snapshot, callSource)
			countPriceSource(&snapshot, putSource)
		}
		if candidate.Accepted {
			snapshot.ValidCandidates++
		} else {
			snapshot.RejectedCandidates++
		}
		snapshot.Candidates = append(snapshot.Candidates, candidate)
	}

	if len(values) < c.cfg.MinimumValidCandidates {
		return snapshot
	}

	// Values are private scratch storage. Sort in place and reuse it for MAD;
	// candidate ordering and all arithmetic remain unchanged.
	snapshot.Value = medianInPlace(values)
	snapshot.BasisToSpot = snapshot.Value - snapshot.Spot
	for i, value := range values {
		values[i] = math.Abs(value - snapshot.Value)
	}
	snapshot.MedianAbsoluteDeviation = medianInPlace(values)
	snapshot.Quality = "GOOD"
	return snapshot
}

func synPlusFairPrice(state upstox.MarketState) (float64, string, bool) {
	if len(state.Depth) > 0 {
		quote := state.Depth[0]
		if quote.BidP > 0 && quote.AskP > 0 && quote.AskP >= quote.BidP {
			quantity := quote.BidQ + quote.AskQ
			if quantity > 0 {
				microprice := (quote.AskP*float64(quote.BidQ) + quote.BidP*float64(quote.AskQ)) / float64(quantity)
				if microprice > 0 {
					return microprice, "MICROPRICE", true
				}
			}
			return (quote.BidP + quote.AskP) / 2, "MID", true
		}
	}
	if state.LTPC != nil && state.LTPC.LTP > 0 {
		return state.LTPC.LTP, "LTP", true
	}
	return 0, "", false
}

func countPriceSource(snapshot *SynPlusSnapshot, source string) {
	switch source {
	case "MICROPRICE":
		snapshot.MicropriceLegs++
	case "MID":
		snapshot.MidLegs++
	case "LTP":
		snapshot.LTPLegs++
	}
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	return medianInPlace(append([]float64(nil), values...))
}

func medianInPlace(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	mid := len(values) / 2
	if len(values)%2 == 1 {
		return values[mid]
	}
	return (values[mid-1] + values[mid]) / 2
}

func absDuration(value time.Duration) time.Duration {
	if value < 0 {
		return -value
	}
	return value
}

func (c *SynPlusCollector) persist(snapshot SynPlusSnapshot) error {
	var buffer bytes.Buffer
	if err := json.NewEncoder(&buffer).Encode(snapshot); err != nil {
		return err
	}
	at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
	path := filepath.Join(
		"research",
		"synthetic",
		"1s",
		at.Format("2006"),
		at.Format("01"),
		at.Format("2006-01-02")+".jsonl",
	)
	if err := c.store.Append(path, buffer.Bytes()); err != nil {
		return err
	}

	if c.chart != nil && snapshot.Value > 0 && strings.EqualFold(snapshot.Quality, string(domain.QualityGood)) && !at.Before(c.chartFinalizedThrough) {
		c.chartSequence++
		bars, err := c.chart.ApplyTick(domain.Tick{
			InstrumentID:     snapshot.InstrumentID,
			Provider:         "qnext-syn-plus-shadow",
			Price:            snapshot.Value,
			EventTime:        at,
			ReceivedTime:     at,
			ProcessedTime:    time.Now().UTC(),
			Sequence:         c.chartSequence,
			Quality:          domain.QualityGood,
			SyntheticVersion: snapshot.Version,
		})
		if err != nil && c.cfg.OnChartError != nil {
			c.cfg.OnChartError(err)
		}
		for _, bar := range bars {
			if bar.Final && bar.Timeframe == "5s" && bar.CloseTime.After(c.chartFinalizedThrough) {
				c.chartFinalizedThrough = bar.CloseTime
			}
		}
	}
	if c.cfg.OnSnapshot != nil {
		c.cfg.OnSnapshot(snapshot)
	}
	return nil
}
