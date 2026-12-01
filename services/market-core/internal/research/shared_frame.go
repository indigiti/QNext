package research

import (
	"errors"
	"fmt"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

// SharedFrameProcessor is a migration/replay entry point, not a live
// subscription owner. One decoded provider frame feeds the existing
// production tick sink and existing research calculation. Neither pricing
// policy, candidate window, nor sampling cadence is redefined here.
// Call Process serially in provider frame order.
type SharedFrameProcessor struct {
	Decoder       upstox.FeedDecoder
	Normalizer    *upstox.Normalizer
	NextSequence  func() uint64
	ProductionKey func(string) bool
	OnTick        func(domain.Tick) error
	Research      upstox.ResearchSink
}

// SharedFrameResult keeps calculation/sink failures independent.
// Decode failure is returned separately because both consumers require
// the same decoded input. Production is always delivered first.
type SharedFrameResult struct {
	ProductionTicks int
	ProductionError error
	ResearchError   error
}

func (p *SharedFrameProcessor) Process(payload []byte, at time.Time, plan upstox.ResearchPlan) (SharedFrameResult, error) {
	if p == nil || p.Decoder == nil || p.Normalizer == nil || p.NextSequence == nil ||
		p.ProductionKey == nil || p.OnTick == nil || p.Research == nil {
		return SharedFrameResult{}, errors.New("shared frame processor requires decoder, normalizer, production selector and both sinks")
	}
	envelope, err := p.Decoder.Decode(payload)
	if err != nil {
		return SharedFrameResult{}, fmt.Errorf("decode shared market frame: %w", err)
	}
	if envelope.Type == "market_info" {
		return SharedFrameResult{}, nil
	}

	var result SharedFrameResult
	ticks, err := p.Normalizer.NormalizeEnvelopeForKeys(envelope, at, p.NextSequence, p.ProductionKey)
	if err != nil {
		result.ProductionError = err
	} else {
		for _, tick := range ticks {
			if err := p.OnTick(tick); err != nil {
				result.ProductionError = err
				break
			}
			result.ProductionTicks++
		}
	}

	// Preserve the original research envelope, including research-only wings
	// and next expiry. The legacy collector retains its original 1s sampling.
	// This synchronous replay adapter must not be installed in the live feed
	// until research persistence has bounded asynchronous isolation.
	result.ResearchError = p.Research.Observe(envelope, plan)
	return result, nil
}
