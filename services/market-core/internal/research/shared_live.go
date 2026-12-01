package research

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

// SharedLiveResearch consumes immutable decoded frames from the existing
// market transport. The bounded mailbox isolates research I/O and contract
// discovery from production. A lost frame or sink failure halts research
// rather than emitting prices from an incomplete stream.
type SharedLiveResearch struct {
	frames  chan upstox.DecodedEnvelope
	updates chan struct{}
	failed  atomic.Bool
	demand  atomic.Pointer[map[string]upstox.SubscriptionMode]
	stage   atomic.Pointer[string]
	last    atomic.Int64
	drops   atomic.Uint64
}

func NewSharedLiveResearch() *SharedLiveResearch {
	return &SharedLiveResearch{
		frames:  make(chan upstox.DecodedEnvelope, 256),
		updates: make(chan struct{}, 1),
	}
}

func (r *SharedLiveResearch) mark(stage string) {
	if previous := r.stage.Load(); previous != nil && *previous == stage {
		return
	}
	r.stage.Store(&stage)
}

func (r *SharedLiveResearch) Status() map[string]any {
	stage := "NOT_STARTED"
	if value := r.stage.Load(); value != nil {
		stage = *value
	}
	return map[string]any{
		"stage": stage, "failed": r.failed.Load(), "queued": len(r.frames),
		"capacity": cap(r.frames), "dropped": r.drops.Load(),
		"last_processed_ms": r.last.Load(), "desired_keys": len(r.Demand()),
	}
}

func (r *SharedLiveResearch) Offer(frame upstox.DecodedEnvelope) {
	if r.failed.Load() {
		return
	}
	select {
	case r.frames <- frame:
	default:
		// Before initial discovery no research subscription is active.
		// A busy production feed must not exhaust the bootstrap mailbox.
		r.drops.Add(1)
		if len(r.Demand()) != 0 {
			r.failed.Store(true)
			r.mark("QUEUE_OVERFLOW")
			r.signal()
		}
	}
}

func (r *SharedLiveResearch) Updates() <-chan struct{} {
	return r.updates
}

func (r *SharedLiveResearch) Demand() map[string]upstox.SubscriptionMode {
	if r.failed.Load() {
		return nil
	}
	if current := r.demand.Load(); current != nil {
		return *current
	}
	return nil
}

func (r *SharedLiveResearch) signal() {
	select {
	case r.updates <- struct{}{}:
	default:
	}
}

func (r *SharedLiveResearch) setPlan(plan upstox.ResearchPlan) {
	demand := upstox.ResearchDemand(plan)
	r.demand.Store(&demand)
	r.signal()
}

// Run owns the existing research plan and collector lifecycle. It does not
// dial any provider. All option basket changes are delivered to the existing
// socket's reconciler, with unchanged current/next expiry and mode tiers.
func (r *SharedLiveResearch) Run(ctx context.Context, source upstox.OptionContractSource, token, underlying string, wing, fullWing int, sink upstox.ResearchSink) error {
	r.mark("WAITING_SPOT")
	defer func() {
		if ctx.Err() != nil {
			r.mark("STOPPED")
		} else if stage := r.stage.Load(); stage == nil || *stage != "QUEUE_OVERFLOW" {
			r.mark("HALTED")
		}
		r.failed.Store(true)
		r.signal()
	}()
	if source == nil || sink == nil {
		return errors.New("shared research requires contract source and sink")
	}
	var contracts []upstox.OptionContract
	var plan upstox.ResearchPlan
	var nextAttempt time.Time
	var day string
	var spot float64
	for {
		if r.failed.Load() {
			return errors.New("shared research mailbox overflow; research halted")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame := <-r.frames:
			if r.failed.Load() {
				return errors.New("shared research mailbox overflow; research halted")
			}
			now := time.Now().UTC()
			currentDay := now.In(time.FixedZone("IST", 19800)).Format("2006-01-02")
			if currentDay != day {
				contracts = nil
				plan = upstox.ResearchPlan{}
				r.setPlan(plan)
				day = currentDay
				spot = 0
			}
			feed, spotPresent := frame.Feeds[underlying]
			if spotPresent && feed.LTPC != nil && feed.LTPC.LTP > 0 {
				spot = feed.LTPC.LTP
			}
			if plan.CurrentExpiry != "" {
				if err := sink.Observe(frame, plan); err != nil {
					return err
				}
				r.last.Store(time.Now().UnixMilli())
				for key := range frame.Feeds {
					if _, ok := plan.Contracts[key]; ok {
						r.mark("OPTION_FRAMES_RECEIVED")
						break
					}
				}
			}
			if spot <= 0 || now.Before(nextAttempt) {
				continue
			}
			if len(contracts) == 0 {
				r.mark("FETCHING_CONTRACTS")
				requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				var err error
				contracts, err = source.Contracts(requestCtx, token, underlying)
				cancel()
				if err != nil || len(contracts) == 0 {
					r.mark("CONTRACT_LOOKUP_FAILED")
					contracts = nil
					nextAttempt = now.Add(15 * time.Second)
					continue
				}
			}
			if plan.CurrentExpiry != "" {
				if !spotPresent {
					continue
				}
				atm, ok := upstox.ResearchATM(contracts, plan.CurrentExpiry, spot)
				if !ok || atm == plan.ATM {
					continue
				}
			}
			r.mark("BUILDING_PLAN")
			next, err := upstox.BuildResearchPlan(contracts, underlying, spot, now, wing, fullWing)
			if err != nil {
				r.mark("PLAN_FAILED")
				contracts = nil
				nextAttempt = now.Add(15 * time.Second)
				continue
			}
			wasEmpty := plan.CurrentExpiry == ""
			plan = next
			r.setPlan(plan)
			r.mark("WAITING_OPTION_FRAMES")
			if wasEmpty {
				if err := sink.Observe(frame, plan); err != nil {
					return err
				}
			}
		}
	}
}
