package research

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

const recoverySpotKey = "NSE_INDEX|Nifty 50"

type recoveryContractSource func(context.Context, string, string) ([]upstox.OptionContract, error)

func (f recoveryContractSource) Contracts(ctx context.Context, token, underlying string) ([]upstox.OptionContract, error) {
	return f(ctx, token, underlying)
}

type recoveryResearchSink func(upstox.DecodedEnvelope, upstox.ResearchPlan) error

func (f recoveryResearchSink) Observe(frame upstox.DecodedEnvelope, plan upstox.ResearchPlan) error {
	return f(frame, plan)
}

func recoveryContracts() []upstox.OptionContract {
	today := time.Now().In(time.FixedZone("IST", 19800))
	var contracts []upstox.OptionContract
	// Use future expiries: same-day expiry is deliberately excluded from
	// watchdog recovery after its close, regardless of WatchdogActive.
	for i, expiry := range []string{today.AddDate(0, 0, 1).Format("2006-01-02"), today.AddDate(0, 0, 8).Format("2006-01-02")} {
		for _, side := range []string{"CE", "PE"} {
			contracts = append(contracts, upstox.OptionContract{
				InstrumentKey: fmt.Sprintf("option-%d-%s", i, side),
				UnderlyingKey: recoverySpotKey, Expiry: expiry, StrikePrice: 25000, InstrumentType: side,
			})
		}
	}
	return contracts
}

func recoverySpotFrame() upstox.DecodedEnvelope {
	return upstox.DecodedEnvelope{
		Type: "live_feed", CurrentTS: fmt.Sprint(time.Now().UnixMilli()),
		Feeds: map[string]upstox.Feed{recoverySpotKey: {LTPC: &upstox.LTPC{LTP: 25000}}},
	}
}

func awaitResearchState(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for research state")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSharedResearchSupervisorRestartsWithoutReplacingTransport(t *testing.T) {
	s := NewSharedResearchSupervisor(func(w *SharedLiveResearch) { w.UnderlyingKey = recoverySpotKey })
	source := recoveryContractSource(func(context.Context, string, string) ([]upstox.OptionContract, error) {
		return recoveryContracts(), nil
	})
	var attempts atomic.Int32
	var observed atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- s.run(ctx, source, "fixture", recoverySpotKey, 1, 1, func() upstox.ResearchSink {
			attempt := attempts.Add(1)
			return recoveryResearchSink(func(_ upstox.DecodedEnvelope, plan upstox.ResearchPlan) error {
				if attempt == 1 {
					return errors.New("fixture persistence failure")
				}
				if plan.CurrentExpiry != "" && plan.NextExpiry != "" {
					observed.Add(1)
				}
				return nil
			})
		}, nil, 5*time.Millisecond, 20*time.Millisecond)
	}()
	initial := s.worker.Load()
	updates := s.Updates()
	s.Offer(recoverySpotFrame())
	awaitResearchState(t, func() bool { return s.worker.Load() != initial })
	if s.Updates() != updates || initial.Demand() != nil {
		t.Fatal("worker replacement changed transport ownership or retained failed demand")
	}
	s.Offer(recoverySpotFrame())
	awaitResearchState(t, func() bool { return observed.Load() > 0 && len(s.Demand()) == 4 })
	if s.Status()["restarts"] != uint64(1) {
		t.Fatalf("unexpected recovery status: %v", s.Status())
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not stop")
	}
}

func TestSharedResearchThrottleDoesNotRetryEveryFrame(t *testing.T) {
	w := NewSharedLiveResearch()
	w.UnderlyingKey = recoverySpotKey
	var calls atomic.Int32
	source := recoveryContractSource(func(context.Context, string, string) ([]upstox.OptionContract, error) {
		calls.Add(1)
		return nil, &upstox.ProviderHTTPError{Operation: "contracts", StatusCode: 429, RetryAfter: 90 * time.Second}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx, source, "fixture", recoverySpotKey, 1, 1, recoveryResearchSink(func(upstox.DecodedEnvelope, upstox.ResearchPlan) error { return nil }))
	}()
	w.Offer(recoverySpotFrame())
	awaitResearchState(t, func() bool {
		return w.Status()["stage"] == "CONTRACT_RATE_LIMITED" && w.retryAt.Load() > time.Now().Add(80*time.Second).UnixMilli()
	})
	for i := 0; i < 20; i++ {
		w.Offer(recoverySpotFrame())
	}
	awaitResearchState(t, func() bool { return len(w.frames) == 0 })
	if calls.Load() != 1 || w.Status()["contract_http_status"] != int64(429) {
		t.Fatalf("throttled API retried: %d, %v", calls.Load(), w.Status())
	}
	cancel()
	<-done
}

func TestSharedResearchStaleFullOptionsReleaseOnlyResearchDemand(t *testing.T) {
	w := NewSharedLiveResearch()
	w.UnderlyingKey = recoverySpotKey
	w.WatchdogActive = func(time.Time) bool { return true }
	w.OptionTimeout = 20 * time.Millisecond
	source := recoveryContractSource(func(context.Context, string, string) ([]upstox.OptionContract, error) {
		return recoveryContracts(), nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx, source, "fixture", recoverySpotKey, 1, 1, recoveryResearchSink(func(upstox.DecodedEnvelope, upstox.ResearchPlan) error { return nil }))
	}()
	w.Offer(recoverySpotFrame())
	awaitResearchState(t, func() bool { return w.Status()["stage"] == "WAITING_OPTION_FRAMES" && len(w.Demand()) == 4 })
	time.Sleep(30 * time.Millisecond)
	w.Offer(recoverySpotFrame())
	select {
	case err := <-done:
		if err == nil || w.Status()["stage"] != "OPTION_FEED_STALE" || len(w.Demand()) != 0 {
			t.Fatalf("stale option lane not isolated: %v %v", err, w.Status())
		}
	case <-time.After(time.Second):
		t.Fatal("stale option watchdog did not fire")
	}
}

func TestTickFlowMailboxIgnoresUnrelatedProductionFrames(t *testing.T) {
	w := NewSharedLiveResearch()
	w.TickFlow = true
	w.UnderlyingKey = recoverySpotKey
	demand := map[string]upstox.SubscriptionMode{"selected-option": ""}
	w.demand.Store(&demand)
	unrelated := upstox.DecodedEnvelope{
		Feeds: map[string]upstox.Feed{"unrelated": {LTPC: &upstox.LTPC{LTP: 100}}},
	}
	for i := 0; i < cap(w.frames)*2; i++ {
		w.Offer(unrelated)
	}
	if len(w.frames) != 0 || w.failed.Load() || w.drops.Load() != 0 {
		t.Fatal("unrelated traffic consumed tick-flow mailbox")
	}
	w.Offer(recoverySpotFrame())
	w.Offer(upstox.DecodedEnvelope{
		Feeds: map[string]upstox.Feed{"selected-option": {LTPC: &upstox.LTPC{LTP: 100}}},
	})
	if len(w.frames) != 2 {
		t.Fatal("selected option or underlying frame was lost")
	}
	w.TickFlow = false
	w.Offer(unrelated)
	if len(w.frames) != 3 {
		t.Fatal("legacy frame delivery semantics changed")
	}
}

func TestSharedResearchSupervisorStopsForCanonicalReplay(t *testing.T) {
	s := NewSharedResearchSupervisor(func(w *SharedLiveResearch) { w.UnderlyingKey = recoverySpotKey })
	source := recoveryContractSource(func(context.Context, string, string) ([]upstox.OptionContract, error) {
		return recoveryContracts(), nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- s.run(ctx, source, "fixture", recoverySpotKey, 1, 1, func() upstox.ResearchSink {
			return recoveryResearchSink(func(upstox.DecodedEnvelope, upstox.ResearchPlan) error {
				return ErrTickFlowRecoveryRequired
			})
		}, nil, time.Millisecond, 5*time.Millisecond)
	}()
	s.Offer(recoverySpotFrame())
	select {
	case err := <-done:
		if !errors.Is(err, ErrTickFlowRecoveryRequired) || s.Status()["restarts"] != uint64(0) || len(s.Demand()) != 0 {
			t.Fatalf("unsafe retry after durable failure: %v %v", err, s.Status())
		}
	case <-ctx.Done():
		t.Fatal("terminal recovery requirement did not stop supervisor")
	}
}

func TestTickFlowPrefetchesContractsBeforeOpeningSpot(t *testing.T) {
	w := NewSharedLiveResearch()
	w.TickFlow = true
	w.UnderlyingKey = recoverySpotKey
	open := time.Now().Add(time.Minute)
	w.WatchdogActive = func(at time.Time) bool { return !at.Before(open) }
	var calls atomic.Int32
	var observations atomic.Int32
	source := recoveryContractSource(func(context.Context, string, string) ([]upstox.OptionContract, error) {
		calls.Add(1)
		return recoveryContracts(), nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx, source, "fixture", recoverySpotKey, 1, 1, recoveryResearchSink(func(upstox.DecodedEnvelope, upstox.ResearchPlan) error {
			observations.Add(1)
			return nil
		}))
	}()
	awaitResearchState(t, func() bool { return w.restStatus.Load() == 200 })
	if len(w.Demand()) != 0 || observations.Load() != 0 {
		t.Fatal("contract prefetch created synthetic observations or demand without spot")
	}
	w.Offer(recoverySpotFrame())
	awaitResearchState(t, func() bool { return observations.Load() > 0 && len(w.Demand()) == 4 })
	if calls.Load() != 1 {
		t.Fatal("opening spot repeated prefetched contract lookup")
	}
	cancel()
	<-done
}
