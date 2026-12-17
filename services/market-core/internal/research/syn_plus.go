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
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

const SynPlusSnapshotSchema = "QNEXT.RESEARCH.SYNTHETIC_SNAPSHOT/1"

type SynPlusConfig struct {
	InstrumentID            string
	Version                 string
	MinimumValidCandidates  int
	MaxLegAge               time.Duration
	MaxLegTimeSkew          time.Duration
	ChartTimeframes         []string
	CompactJournalFrom      time.Time
	PermanentDependencyFrom time.Time
	OnSnapshot              func(SynPlusSnapshot)
	OnSnapshotChecked       func(SynPlusSnapshot) error
	OnChartError            func(error)
	OnClockChecked          func(time.Time) error
	TickFlow                bool
	TickFlowStartAfter      time.Time
	TickFlowInitialCount    int
	TickFlowInitialBytes    int64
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
	TickOrdinal             uint32             `json:"tick_ordinal,omitempty"`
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

// SYN+ needs only the best quote, LTP and observation timestamp. Do not
// retain rich depth/Greeks pointers from the shared research envelope.
type synPlusLeg struct {
	quote     upstox.Quote
	ltp       float64
	updatedAt time.Time
}

func captureSynPlusLeg(state upstox.MarketState, at time.Time) synPlusLeg {
	leg := synPlusLeg{updatedAt: at}
	if len(state.Depth) > 0 {
		leg.quote = state.Depth[0]
	}
	if state.LTPC != nil {
		leg.ltp = state.LTPC.LTP
	}
	return leg
}

type synPlusPair struct {
	callKey string
	putKey  string
}

type SynPlusCollector struct {
	store     *JSONLStore
	ownsStore bool
	cfg       SynPlusConfig
	chart     *pipeline.Pipeline

	mu            sync.Mutex
	legs          map[string]synPlusLeg
	spot          float64
	lastBucket    time.Time
	lastSource    int64
	chartSequence uint64
	closed        bool
	tickPlan      upstox.ResearchPlan
	tickPending   []SynPlusSnapshot
	tickLast      SynPlusSnapshot
	tickLastFrame int64
	tickFailure   error
	tickLate      uint64
	tickRejected  uint64
	tickEvaluated int64
	tickClockMS   int64
	tickDay       time.Time
	tickCount     int
	tickBytes     int64

	// Private scratch is reused only under the collector lock. Published
	// candidate diagnostics are never backed by these buffers.
	pairScratch   map[float64]synPlusPair
	strikeScratch []float64
	valueScratch  []float64
	pairCount     int
	pairReusable  bool
	encodeScratch bytes.Buffer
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

	if !cfg.CompactJournalFrom.IsZero() && !cfg.CompactJournalFrom.Equal(cfg.CompactJournalFrom.UTC().Truncate(24*time.Hour)) {
		return nil, errors.New("compact SYN+ journal requires a UTC day boundary")
	}

	var chart *pipeline.Pipeline
	if len(cfg.ChartTimeframes) > 0 {
		var err error
		chartStore := history.New(store.root)
		if !cfg.PermanentDependencyFrom.IsZero() {
			err = chartStore.EnablePermanentDependencyOmission(cfg.PermanentDependencyFrom,
				map[string]bool{cfg.InstrumentID: true}, nil, pipeline.HistoricalSourceTimeframe,
				pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent)
			if err != nil && cfg.OnChartError != nil {
				cfg.OnChartError(err)
			}
		}
		chart, err = pipeline.New(
			candle.New("candle-v2-session-aligned-shadow"),
			chartStore,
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
		tickDay:   cfg.TickFlowStartAfter.UTC().Truncate(24 * time.Hour),
		tickCount: cfg.TickFlowInitialCount,
		tickBytes: cfg.TickFlowInitialBytes,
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

	if c.cfg.TickFlow {
		return c.observeTickFlow(update)
	}
	plan := update.Plan
	if marketcalendar.IndexExpiryClosed(update.SourceTime, plan.CurrentExpiry) {
		clear(c.legs)
		c.lastBucket = time.Time{}
		c.lastSource = 0
		return nil
	}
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
		c.legs[key] = captureSynPlusLeg(entry.State, entry.UpdatedAt)
	}
	c.lastSource = update.SourceMS
	return nil
}

// ResetLiveState discards incomplete research state after a consumer gap.
// Keep chart sequence and persisted history; never synthesize missed prices.
func (c *SynPlusCollector) ResetLiveState() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.legs)
	c.spot = 0
	c.lastBucket = time.Time{}
	c.lastSource = 0
	c.tickPlan = upstox.ResearchPlan{}
	// The accepted prefix precedes the mailbox gap. Commit it before
	// resetting option state; never silently discard accepted prices.
	if c.cfg.TickFlow && c.tickFailure == nil {
		_ = c.flushTickFlow()
	}
}

func (c *SynPlusCollector) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	var err error
	if c.cfg.TickFlow {
		err = c.flushTickFlow()
	}
	c.closed = true
	c.mu.Unlock()
	if c.ownsStore {
		return errors.Join(err, c.store.Close())
	}
	return err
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

	pairs, strikes := c.preparePairs(plan)
	values := c.valueScratch[:0]
	if cap(values) < len(strikes) {
		values = make([]float64, 0, len(strikes))
	}
	c.valueScratch = values
	if len(strikes) > 0 && !c.cfg.TickFlow {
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
		case at.Before(call.updatedAt) || at.Before(put.updatedAt) || at.Sub(call.updatedAt) > c.cfg.MaxLegAge || at.Sub(put.updatedAt) > c.cfg.MaxLegAge:
			candidate.RejectionReason = "STALE_LEG"
		case absDuration(call.updatedAt.Sub(put.updatedAt)) > c.cfg.MaxLegTimeSkew:
			candidate.RejectionReason = "LEG_TIME_SKEW"
		default:
			callPrice, callSource, okCall := call.fairPrice()
			putPrice, putSource, okPut := put.fairPrice()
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
		if !c.cfg.TickFlow {
			snapshot.Candidates = append(snapshot.Candidates, candidate)
		}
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

// Reuse the sorted topology only after exact membership/strike/side checks.
// Unknown or ambiguous sides retain the original rebuild path. Freshness,
// fair prices, quality and median are still evaluated on every snapshot.
func (c *SynPlusCollector) preparePairs(plan upstox.ResearchPlan) (map[float64]synPlusPair, []float64) {
	if c.pairReusable {
		count := 0
		matches := true
		for key, contract := range plan.Contracts {
			if contract.Expiry != plan.CurrentExpiry {
				continue
			}
			count++
			pair, exists := c.pairScratch[contract.StrikePrice]
			if !exists || key == "" {
				matches = false
				break
			}
			switch strings.ToUpper(strings.TrimSpace(contract.InstrumentType)) {
			case "CE", "CALL":
				matches = pair.callKey == key
			case "PE", "PUT":
				matches = pair.putKey == key
			default:
				matches = false
			}
			if !matches {
				break
			}
		}
		if matches && count == c.pairCount {
			return c.pairScratch, c.strikeScratch
		}
	}

	if c.pairScratch == nil {
		c.pairScratch = make(map[float64]synPlusPair)
	}
	pairs := c.pairScratch
	clear(pairs)
	c.pairCount = 0
	c.pairReusable = true
	for key, contract := range plan.Contracts {
		if contract.Expiry != plan.CurrentExpiry {
			continue
		}
		c.pairCount++
		entry := pairs[contract.StrikePrice]
		if key == "" || math.IsNaN(contract.StrikePrice) {
			c.pairReusable = false
		}
		switch strings.ToUpper(strings.TrimSpace(contract.InstrumentType)) {
		case "CE", "CALL":
			if entry.callKey != "" {
				c.pairReusable = false
			}
			entry.callKey = key
		case "PE", "PUT":
			if entry.putKey != "" {
				c.pairReusable = false
			}
			entry.putKey = key
		default:
			c.pairReusable = false
		}
		pairs[contract.StrikePrice] = entry
	}
	strikes := c.strikeScratch[:0]
	if cap(strikes) < len(pairs) {
		strikes = make([]float64, 0, len(pairs))
	}
	for strike := range pairs {
		strikes = append(strikes, strike)
	}
	sort.Float64s(strikes)
	c.strikeScratch = strikes
	return pairs, strikes
}

func synPlusFairPrice(state upstox.MarketState) (float64, string, bool) {
	return captureSynPlusLeg(state, time.Time{}).fairPrice()
}

func (leg synPlusLeg) fairPrice() (float64, string, bool) {
	quote := leg.quote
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
	if leg.ltp > 0 {
		return leg.ltp, "LTP", true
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
	if marketcalendar.IndexExpiryClosed(time.UnixMilli(snapshot.SnapshotAtMS), snapshot.Expiry) {
		return nil
	}
	buffer := &c.encodeScratch
	buffer.Reset()
	defer releaseResearchBuffer(buffer)
	journal := snapshot
	if !c.cfg.CompactJournalFrom.IsZero() && !time.UnixMilli(snapshot.SnapshotAtMS).Before(c.cfg.CompactJournalFrom) {
		// Retain every summary/recovery field; candidate diagnostics remain
		// available to live callbacks without being repeated on disk.
		journal.Candidates = nil
	}
	if err := json.NewEncoder(buffer).Encode(journal); err != nil {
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

	return c.publishSnapshot(snapshot)
}

func (c *SynPlusCollector) publishSnapshot(snapshot SynPlusSnapshot) error {
	at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
	if c.chart != nil && snapshot.Value > 0 && strings.EqualFold(snapshot.Quality, string(domain.QualityGood)) {
		c.chartSequence++
		_, err := c.chart.ApplyTick(domain.Tick{
			InstrumentID:     snapshot.InstrumentID,
			Provider:         "qnext-syn-plus-shadow",
			Price:            snapshot.Value,
			EventTime:        at,
			ReceivedTime:     at,
			ProcessedTime:    time.Now().UTC(),
			Sequence:         c.chartSequence,
			Quality:          domain.QualityGood,
			SyntheticVersion: snapshot.Version,
			SourceExpiry:     snapshot.Expiry,
		})
		if err != nil && c.cfg.OnChartError != nil {
			c.cfg.OnChartError(err)
		}
	}
	if c.cfg.OnSnapshot != nil {
		c.cfg.OnSnapshot(snapshot)
	}
	if c.cfg.OnSnapshotChecked != nil {
		return c.cfg.OnSnapshotChecked(snapshot)
	}
	return nil
}
