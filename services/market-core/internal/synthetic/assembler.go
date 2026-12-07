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

type strikePair struct {
	strike float64
	callID string
	putID  string
}

type Assembler struct {
	mu         sync.Mutex
	def        Definition
	bindings   map[string]LegBinding
	pairs      []strikePair
	latest     map[string]domain.Tick
	candidates []Candidate
	values     []float64
	nextSeq    func() uint64
}

func NewAssembler(def Definition, legs []LegBinding, nextSeq func() uint64) (*Assembler, error) {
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

	pairs := make([]strikePair, 0, len(byStrike))
	for strike, pair := range byStrike {
		pairs = append(pairs, strikePair{strike: strike, callID: pair[LegCall], putID: pair[LegPut]})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].strike < pairs[j].strike })
	return &Assembler{
		def:        def,
		bindings:   bindings,
		pairs:      pairs,
		latest:     make(map[string]domain.Tick, len(bindings)),
		candidates: make([]Candidate, len(pairs)),
		values:     make([]float64, 0, len(pairs)),
		nextSeq:    nextSeq,
	}, nil
}

// SetRouteObserver publishes the immutable fixed-basket input membership.
func (a *Assembler) SetRouteObserver(observer func([]string, bool)) {
	if observer == nil {
		return
	}
	ids := make([]string, 0, len(a.bindings))
	for id := range a.bindings {
		ids = append(ids, id)
	}
	observer(ids, false)
}

func (a *Assembler) Apply(tick domain.Tick) (domain.Tick, bool, error) {
	// Bindings are immutable after construction. Unrelated ticks need no lock.
	if _, ok := a.bindings[tick.InstrumentID]; !ok {
		return domain.Tick{}, false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if tick.EventTime.IsZero() || tick.Price <= 0 {
		return domain.Tick{}, false, errors.New("synthetic leg tick requires event time and positive price")
	}
	a.latest[tick.InstrumentID] = tick

	at := tick.EventTime.UTC()
	for _, latest := range a.latest {
		if latest.EventTime.After(at) {
			at = latest.EventTime.UTC()
		}
	}

	for i, pair := range a.pairs {
		call := a.latest[pair.callID]
		put := a.latest[pair.putID]
		a.candidates[i] = Candidate{
			Strike:        pair.strike,
			CallPrice:     call.Price,
			PutPrice:      put.Price,
			CallEventTime: call.EventTime,
			PutEventTime:  put.EventTime,
		}
	}

	observation, err := compute(a.def, at, a.candidates, a.values, false)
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
