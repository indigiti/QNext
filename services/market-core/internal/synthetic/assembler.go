package synthetic

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

const SyntheticProvider = "qnext-synthetic"

type LegSide string

const (
	LegCall LegSide = "CALL"
	LegPut  LegSide = "PUT"
)

type LegBinding struct {
	InstrumentID string
	Strike       float64
	Side         LegSide
}

type Assembler struct {
	mu       sync.Mutex
	def      Definition
	bindings map[string]LegBinding
	byStrike map[float64]map[LegSide]string
	latest   map[string]domain.Tick
	nextSeq  func() uint64
	pricing  LegPricing
}

// LegPricing selects the price from the same normalized option tick.
// Returning zero means that the selected pricing input is unavailable.
type LegPricing func(domain.Tick) float64

func CanonicalLegPrice(tick domain.Tick) float64 { return tick.Price }
func LastTradedLegPrice(tick domain.Tick) float64 { return tick.OptionLTP }

func NewAssembler(def Definition, legs []LegBinding, nextSeq func() uint64) (*Assembler, error) {
	return NewAssemblerWithPricing(def, legs, nextSeq, CanonicalLegPrice)
}

// NewAssemblerWithPricing allows new definitions to select a price without
// changing the feed, subscription basket or existing production definition.
func NewAssemblerWithPricing(def Definition, legs []LegBinding, nextSeq func() uint64, pricing LegPricing) (*Assembler, error) {
	if pricing == nil {
		return nil, errors.New("synthetic leg pricing is required")
	}
	if def.ID == "" || def.Version == "" {
		return nil, errors.New("synthetic definition requires id and version")
	}
	if nextSeq == nil {
		return nil, errors.New("synthetic sequence generator is required")
	}
	if len(legs) == 0 {
		return nil, errors.New("synthetic legs are required")
	}

	bindings := make(map[string]LegBinding, len(legs))
	byStrike := make(map[float64]map[LegSide]string)
	for _, leg := range legs {
		if leg.InstrumentID == "" || leg.Strike <= 0 {
			return nil, errors.New("synthetic leg requires instrument and positive strike")
		}
		if leg.Side != LegCall && leg.Side != LegPut {
			return nil, errors.New("synthetic leg side must be CALL or PUT")
		}
		if _, exists := bindings[leg.InstrumentID]; exists {
			return nil, errors.New("duplicate synthetic leg instrument")
		}
		if byStrike[leg.Strike] == nil {
			byStrike[leg.Strike] = make(map[LegSide]string)
		}
		if _, exists := byStrike[leg.Strike][leg.Side]; exists {
			return nil, errors.New("duplicate synthetic leg side for strike")
		}
		bindings[leg.InstrumentID] = leg
		byStrike[leg.Strike][leg.Side] = leg.InstrumentID
	}
	for _, pair := range byStrike {
		if pair[LegCall] == "" || pair[LegPut] == "" {
			return nil, errors.New("every synthetic strike requires call and put legs")
		}
	}

	return &Assembler{
		def:      def,
		bindings: bindings,
		byStrike: byStrike,
		latest:   make(map[string]domain.Tick),
		nextSeq:  nextSeq,
		pricing:  pricing,
	}, nil
}

func (a *Assembler) Apply(tick domain.Tick) (domain.Tick, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.bindings[tick.InstrumentID]; !ok {
		return domain.Tick{}, false, nil
	}
	if tick.EventTime.IsZero() || tick.Price <= 0 {
		return domain.Tick{}, false, errors.New("synthetic leg tick requires event time and positive price")
	}
	a.latest[tick.InstrumentID] = tick

	strikes := make([]float64, 0, len(a.byStrike))
	for strike := range a.byStrike {
		strikes = append(strikes, strike)
	}
	sort.Float64s(strikes)

	at := tick.EventTime.UTC()
	for _, latest := range a.latest {
		if latest.EventTime.After(at) {
			at = latest.EventTime.UTC()
		}
	}

	candidates := make([]Candidate, 0, len(strikes))
	for _, strike := range strikes {
		pair := a.byStrike[strike]
		call := a.latest[pair[LegCall]]
		put := a.latest[pair[LegPut]]
		callPrice, putPrice := a.pricing(call), a.pricing(put)
		// Never substitute the canonical price for a missing strategy input.
		// Missing timestamps use the existing quality rejection path.
		if callPrice <= 0 {
			call.EventTime = time.Time{}
		}
		if putPrice <= 0 {
			put.EventTime = time.Time{}
		}
		candidates = append(candidates, Candidate{
			Strike:        strike,
			CallPrice:     callPrice,
			PutPrice:      putPrice,
			CallEventTime: call.EventTime,
			PutEventTime:  put.EventTime,
		})
	}

	observation, err := Compute(a.def, at, candidates)
	if err != nil {
		return domain.Tick{}, false, err
	}
	if observation.Quality != domain.QualityGood {
		return domain.Tick{}, false, nil
	}

	received := tick.ReceivedTime
	processed := tick.ProcessedTime
	if processed.IsZero() {
		processed = time.Now().UTC()
	}

	return domain.Tick{
		InstrumentID:     a.def.ID,
		Provider:         SyntheticProvider,
		Price:            observation.Value,
		Quantity:         tick.Quantity,
		EventTime:        observation.EventTime,
		ReceivedTime:     received,
		ProcessedTime:    processed,
		Sequence:         a.nextSeq(),
		Quality:          observation.Quality,
		SyntheticVersion: a.def.Version,
	}, true, nil
}
