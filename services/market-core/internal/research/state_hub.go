package research

import (
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

type ResearchStateEntry struct {
	State     upstox.MarketState
	UpdatedAt time.Time
}

type ResearchStateUpdate struct {
	SourceMS    int64
	SourceTime  time.Time
	Plan        upstox.ResearchPlan
	Spot        float64
	SpotUpdated bool
	Updates     map[string]ResearchStateEntry
}

type ResearchStateConsumer interface {
	ObserveState(ResearchStateUpdate) error
}

// ResearchStateHub normalizes rich Upstox state once and fans the normalized
// update out to research consumers. It also retains the latest rich state for
// future research consumers without coupling them to the production feed.
type ResearchStateHub struct {
	mu sync.Mutex

	spot             float64
	state            map[string]ResearchStateEntry
	consumers        []ResearchStateConsumer
	parallelBoundary bool
	lastBucket       time.Time
}

func NewResearchStateHub(consumers ...ResearchStateConsumer) *ResearchStateHub {
	return &ResearchStateHub{
		state:     make(map[string]ResearchStateEntry),
		consumers: append([]ResearchStateConsumer(nil), consumers...),
	}
}

// NewChartResearchStateHub fans out identical updates without retaining a
// redundant rich snapshot. The production consumers already own their live
// state and never use Snapshot; diagnostic/replay callers keep the old API.
func NewChartResearchStateHub(consumers ...ResearchStateConsumer) *ResearchStateHub {
	return &ResearchStateHub{consumers: append([]ResearchStateConsumer(nil), consumers...)}
}

// NewParallelResearchStateHub is restricted to independent consumers that
// treat normalized updates as read-only and own distinct persistence paths.
// It overlaps second-boundary durable writes without accepting unflushed
// snapshots or changing per-consumer event order.
func NewParallelResearchStateHub(options *OptionsCollector, plus *SynPlusCollector) *ResearchStateHub {
	hub := NewResearchStateHub(options, plus)
	hub.parallelBoundary = true
	return hub
}

func (h *ResearchStateHub) Observe(envelope upstox.DecodedEnvelope, plan upstox.ResearchPlan) error {
	sourceMS, err := strconv.ParseInt(envelope.CurrentTS, 10, 64)
	if err != nil || sourceMS <= 0 {
		if envelope.Type == "market_info" {
			return nil
		}
		return errors.New("research envelope has invalid currentTs")
	}
	sourceTime := time.UnixMilli(sourceMS).UTC()

	h.mu.Lock()
	defer h.mu.Unlock()

	for key := range h.state {
		if _, selected := plan.Contracts[key]; !selected {
			delete(h.state, key)
		}
	}

	update := ResearchStateUpdate{
		SourceMS:   sourceMS,
		SourceTime: sourceTime,
		Plan:       plan,
		Spot:       h.spot,
	}
	if feed, ok := envelope.Feeds[plan.UnderlyingKey]; ok && feed.LTPC != nil && feed.LTPC.LTP > 0 {
		h.spot = feed.LTPC.LTP
		update.Spot = h.spot
		update.SpotUpdated = true
	}

	// Sparse feed frames need not scan every subscribed contract.
	for providerKey, feed := range envelope.Feeds {
		if _, ok := plan.Contracts[providerKey]; !ok {
			continue
		}
		market, ok := feed.ResearchState()
		if !ok {
			continue
		}
		entry := ResearchStateEntry{State: market, UpdatedAt: sourceTime}
		if h.state != nil {
			h.state[providerKey] = entry
		}
		if update.Updates == nil {
			update.Updates = make(map[string]ResearchStateEntry)
		}
		update.Updates[providerKey] = entry
	}

	bucket := sourceTime.Truncate(time.Second)
	boundary := !h.lastBucket.IsZero() && bucket.After(h.lastBucket)
	if bucket.After(h.lastBucket) {
		h.lastBucket = bucket
	}
	if h.parallelBoundary && boundary {
		// Exactly two independent consumers, and only one outstanding
		// boundary per hub. Wait for both durable results before next frame.
		var results [2]error
		var wg sync.WaitGroup
		for i, consumer := range h.consumers {
			if consumer == nil {
				continue
			}
			wg.Add(1)
			go func(i int, consumer ResearchStateConsumer) {
				defer wg.Done()
				results[i] = consumer.ObserveState(update)
			}(i, consumer)
		}
		wg.Wait()
		return errors.Join(results[:]...)
	}
	for _, consumer := range h.consumers {
		if consumer == nil {
			continue
		}
		if err := consumer.ObserveState(update); err != nil {
			return err
		}
	}
	return nil
}

func (h *ResearchStateHub) Snapshot() (float64, map[string]ResearchStateEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := make(map[string]ResearchStateEntry, len(h.state))
	for key, entry := range h.state {
		state[key] = entry
	}
	return h.spot, state
}

// AdvanceResearchClock preserves consumer ordering under the hub lock.
func (h *ResearchStateHub) AdvanceResearchClock(now time.Time, sample bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, consumer := range h.consumers {
		if clock, ok := consumer.(interface {
			AdvanceResearchClock(time.Time, bool) error
		}); ok {
			if err := clock.AdvanceResearchClock(now, sample); err != nil {
				return err
			}
		}
	}
	return nil
}
