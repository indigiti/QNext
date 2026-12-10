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

type indexedLeg struct {
	index int
	side  LegSide
}

type Assembler struct {
	mu         sync.Mutex
	def        Definition
	bindings   map[string]indexedLeg
	candidates []Candidate
	values     []float64
	at         time.Time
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
	indexed := make(map[string]indexedLeg, len(bindings))
	candidates := make([]Candidate, len(pairs))
	for i, pair := range pairs {
		indexed[pair.callID] = indexedLeg{index: i, side: LegCall}
		indexed[pair.putID] = indexedLeg{index: i, side: LegPut}
		candidates[i].Strike = pair.strike
	}
	return &Assembler{
		def:        def,
		bindings:   indexed,
		candidates: candidates,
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
	leg, ok := a.bindings[tick.InstrumentID]
	if !ok {
		return domain.Tick{}, false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if tick.EventTime.IsZero() || tick.Price <= 0 {
		return domain.Tick{}, false, errors.New("synthetic leg tick requires event time and positive price")
	}
	// Update only the triggering strike. Still evaluate every candidate at the
	// current basket clock: unchanged legs can become stale as time advances.
	candidate := &a.candidates[leg.index]
	var previous time.Time
	if leg.side == LegCall {
		previous = candidate.CallEventTime
		candidate.CallPrice = tick.Price
		candidate.CallEventTime = tick.EventTime
	} else {
		previous = candidate.PutEventTime
		candidate.PutPrice = tick.Price
		candidate.PutEventTime = tick.EventTime
	}

	at := tick.EventTime.UTC()
	if a.at.IsZero() || at.After(a.at) {
		a.at = at
	} else if !previous.IsZero() && previous.UTC().Equal(a.at) && at.Before(a.at) {
		// Preserve the original latest-per-leg semantics for out-of-order ticks.
		// Replacing a maximum timestamp with an older one can move the basket
		// clock backwards, even when another leg ties the previous maximum.
		a.at = at
		for _, c := range a.candidates {
			if !c.CallEventTime.IsZero() && c.CallEventTime.After(a.at) {
				a.at = c.CallEventTime.UTC()
			}
			if !c.PutEventTime.IsZero() && c.PutEventTime.After(a.at) {
				a.at = c.PutEventTime.UTC()
			}
		}
	}

	observation, err := compute(a.def, a.at, a.candidates, a.values, false)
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
