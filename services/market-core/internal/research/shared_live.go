package research

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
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

	// Configured before Run starts; the wire never changes these hooks.
	ValidateDemand func(map[string]upstox.SubscriptionMode) error
	WatchdogActive func(time.Time) bool
	OptionTimeout  time.Duration
	TickFlow       bool
	UnderlyingKey  string

	lastFull   atomic.Int64
	restStatus atomic.Int64
	retryAt    atomic.Int64
	planInfo   atomic.Pointer[sharedPlanInfo]
}

type sharedPlanInfo struct {
	current, next string
	full, greeks  int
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
	status := map[string]any{
		"stage": stage, "failed": r.failed.Load(), "queued": len(r.frames),
		"capacity": cap(r.frames), "dropped": r.drops.Load(),
		"last_processed_ms": r.last.Load(), "desired_keys": len(r.Demand()),
		"last_full_option_ms": r.lastFull.Load(), "contract_http_status": r.restStatus.Load(),
		"retry_at_ms": r.retryAt.Load(),
	}
	if plan := r.planInfo.Load(); plan != nil {
		status["current_expiry"] = plan.current
		status["next_expiry"] = plan.next
		status["full_keys"] = plan.full
		status["greek_keys"] = plan.greeks
	}
	return status
}

func (r *SharedLiveResearch) Offer(frame upstox.DecodedEnvelope) {
	if r.failed.Load() {
		return
	}
	// Contract lookup is synchronous in the worker. Before subscription,
	// unrelated production traffic cannot help discovery and must not fill
	// the mailbox. Preserve the full normal stream once demand is active.
	if r.UnderlyingKey != "" && len(r.Demand()) == 0 {
		feed, ok := frame.Feeds[r.UnderlyingKey]
		if !ok || feed.LTPC == nil || feed.LTPC.LTP <= 0 {
			return
		}
	}
	// Tick flow has its own event-time clock. Unrelated production frames
	// cannot update the selected basket and must not compete for its mailbox.
	// Keep legacy sampling semantics and bootstrap discovery unchanged.
	if r.TickFlow && len(r.Demand()) != 0 && !r.relevantTickFrame(frame) {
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

func (r *SharedLiveResearch) relevantTickFrame(frame upstox.DecodedEnvelope) bool {
	if _, ok := frame.Feeds[r.UnderlyingKey]; ok {
		return true
	}
	demand := r.Demand()
	for key := range frame.Feeds {
		if _, ok := demand[key]; ok {
			return true
		}
	}
	return false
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
	previous := r.planInfo.Load()
	if previous == nil || previous.current != plan.CurrentExpiry {
		r.lastFull.Store(0)
	}
	r.planInfo.Store(&sharedPlanInfo{
		current: plan.CurrentExpiry, next: plan.NextExpiry,
		full: len(plan.FullKeys), greeks: len(plan.GreekKeys),
	})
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
		} else if stage := r.stage.Load(); stage == nil || (*stage != "QUEUE_OVERFLOW" && *stage != "OPTION_FEED_STALE" && *stage != "SINK_FAILED") {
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
	var lastFullAt, lastSpotAt time.Time
	var failures int
	var day string
	var spot float64
	interval := time.Second
	if r.TickFlow {
		interval = 25 * time.Millisecond
	}
	clock := time.NewTicker(interval)
	defer clock.Stop()
	rollDay := func(now time.Time) {
		currentDay := now.In(time.FixedZone("IST", 19800)).Format("2006-01-02")
		if currentDay != day {
			contracts = nil
			plan = upstox.ResearchPlan{}
			r.setPlan(plan)
			day = currentDay
			spot = 0
			lastFullAt, lastSpotAt = time.Time{}, time.Time{}
			// Keep a provider-directed cooldown across the date boundary.
			if !now.Before(nextAttempt) {
				nextAttempt = time.Time{}
				r.retryAt.Store(0)
			}
		}
	}
	fetchContracts := func() bool {
		r.mark("FETCHING_CONTRACTS")
		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		contracts, err = source.Contracts(requestCtx, token, underlying)
		cancel()
		if err != nil || len(contracts) == 0 {
			status := upstox.ProviderHTTPStatus(err)
			r.restStatus.Store(int64(status))
			switch status {
			case http.StatusTooManyRequests:
				r.mark("CONTRACT_RATE_LIMITED")
			case http.StatusUnauthorized, http.StatusForbidden:
				r.mark("CONTRACT_ACCESS_BLOCKED")
			default:
				r.mark("CONTRACT_LOOKUP_FAILED")
			}
			failures++
			contracts = nil
			delay := 15 * time.Second * time.Duration(1<<min(failures-1, 4))
			nextAttempt = time.Now().Add(upstox.ProviderRetryDelay(err, delay))
			r.retryAt.Store(nextAttempt.UnixMilli())
			return false
		}
		failures = 0
		r.restStatus.Store(http.StatusOK)
		r.retryAt.Store(0)
		return true
	}
	onClock := func(now time.Time) error {
		active := r.WatchdogActive != nil && r.WatchdogActive(now)
		// Warm contract discovery shortly before the session without waiting
		// for the opening spot tick. No new subscriptions or prices are made.
		if r.TickFlow && r.WatchdogActive != nil && !active && r.WatchdogActive(now.Add(2*time.Minute)) {
			rollDay(now)
			if len(contracts) == 0 && !now.Before(nextAttempt) && len(r.frames) == 0 {
				fetchContracts()
			}
		}
		if active && len(r.frames) == 0 && plan.CurrentExpiry != "" && !marketcalendar.IndexExpiryClosed(now, plan.CurrentExpiry) &&
			r.OptionTimeout > 0 && !lastFullAt.IsZero() && now.Sub(lastFullAt) >= r.OptionTimeout {
			r.mark("OPTION_FEED_STALE")
			return errors.New("current expiry full option feed is stale")
		}
		if clocked, ok := sink.(interface {
			AdvanceResearchClock(time.Time, bool) error
		}); ok {
			if err := clocked.AdvanceResearchClock(now, len(r.frames) == 0); err != nil {
				r.mark("SINK_FAILED")
				return err
			}
		}
		return nil
	}
	for {
		if r.failed.Load() {
			return errors.New("shared research mailbox overflow; research halted")
		}
		// Under sustained input, give a ready tick-flow commit clock priority
		// over the next frame. Sampling still requires an empty mailbox.
		if r.TickFlow {
			select {
			case now := <-clock.C:
				if err := onClock(now); err != nil {
					return err
				}
			default:
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-clock.C:
			if err := onClock(now); err != nil {
				return err
			}
		case frame := <-r.frames:
			if r.failed.Load() {
				return errors.New("shared research mailbox overflow; research halted")
			}
			now := time.Now().UTC()
			rollDay(now)
			feed, spotPresent := frame.Feeds[underlying]
			if spotPresent && feed.LTPC != nil && feed.LTPC.LTP > 0 {
				spot = feed.LTPC.LTP
				lastSpotAt = now
			}
			if plan.CurrentExpiry != "" && upstox.ResearchExpiryUnavailable(underlying, plan.CurrentExpiry, now) {
				// Retire expired demand even when ATM is unchanged or the
				// replacement chain cannot yet satisfy the capacity policy.
				plan = upstox.ResearchPlan{}
				r.setPlan(plan)
				lastFullAt = time.Time{}
				r.mark("EXPIRY_REPLAN")
			}
			if plan.CurrentExpiry != "" {
				for key, option := range frame.Feeds {
					contract, selected := plan.Contracts[key]
					if selected && contract.Expiry == plan.CurrentExpiry && option.FullFeed != nil && option.FullFeed.LTPC != nil {
						lastFullAt = now
						r.lastFull.Store(now.UnixMilli())
						r.mark("OPTION_FRAMES_RECEIVED")
						break
					}
				}
				// A healthy spot stream does not prove that the option lane
				// is alive. Recover only during the configured live session.
				if r.OptionTimeout > 0 && r.WatchdogActive != nil && r.WatchdogActive(now) &&
					!marketcalendar.IndexExpiryClosed(now, plan.CurrentExpiry) &&
					!lastSpotAt.IsZero() && now.Sub(lastSpotAt) <= 10*time.Second &&
					!lastFullAt.IsZero() && now.Sub(lastFullAt) >= r.OptionTimeout {
					r.mark("OPTION_FEED_STALE")
					return errors.New("current expiry full option feed is stale")
				}
				if err := sink.Observe(frame, plan); err != nil {
					r.mark("SINK_FAILED")
					return err
				}
				r.last.Store(time.Now().UnixMilli())
			}
			if spot <= 0 || now.Before(nextAttempt) {
				continue
			}
			if len(contracts) == 0 && !fetchContracts() {
				continue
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
				nextAttempt = now.Add(30 * time.Second)
				r.retryAt.Store(nextAttempt.UnixMilli())
				continue
			}
			if r.ValidateDemand != nil {
				if err := r.ValidateDemand(upstox.ResearchDemand(next)); err != nil {
					r.mark("CAPACITY_REJECTED")
					nextAttempt = now.Add(30 * time.Second)
					r.retryAt.Store(nextAttempt.UnixMilli())
					continue
				}
			}
			r.retryAt.Store(0)
			wasEmpty := plan.CurrentExpiry == ""
			expiryChanged := plan.CurrentExpiry != next.CurrentExpiry
			plan = next
			r.setPlan(plan)
			// ATM changes cannot extend the watchdog indefinitely when
			// no current-expiry option frames are actually arriving.
			if expiryChanged || lastFullAt.IsZero() {
				lastFullAt = now
			}
			r.mark("WAITING_OPTION_FRAMES")
			if wasEmpty {
				if err := sink.Observe(frame, plan); err != nil {
					r.mark("SINK_FAILED")
					return err
				}
				r.last.Store(time.Now().UnixMilli())
			}
		}
	}
}
