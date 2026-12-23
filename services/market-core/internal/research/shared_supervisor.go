package research

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

// SharedResearchSupervisor rotates only the research consumer, never the
// production socket. A new mailbox cannot receive an old worker's queued
// frames. The stable update channel preserves wire subscription ownership.
type SharedResearchSupervisor struct {
	worker   atomic.Pointer[SharedLiveResearch]
	updates  chan struct{}
	restarts atomic.Uint64
	dropped  atomic.Uint64
	retryAt  atomic.Int64

	configure func(*SharedLiveResearch)
}

func NewSharedResearchSupervisor(configure func(*SharedLiveResearch)) *SharedResearchSupervisor {
	s := &SharedResearchSupervisor{updates: make(chan struct{}, 1), configure: configure}
	s.worker.Store(s.newWorker())
	return s
}

func (s *SharedResearchSupervisor) newWorker() *SharedLiveResearch {
	worker := NewSharedLiveResearch()
	worker.updates = s.updates
	if s.configure != nil {
		s.configure(worker)
	}
	return worker
}

func (s *SharedResearchSupervisor) Offer(frame upstox.DecodedEnvelope) {
	s.worker.Load().Offer(frame)
}

func (s *SharedResearchSupervisor) Demand() map[string]upstox.SubscriptionMode {
	return s.worker.Load().Demand()
}

func (s *SharedResearchSupervisor) Updates() <-chan struct{} {
	return s.updates
}

func (s *SharedResearchSupervisor) Status() map[string]any {
	status := s.worker.Load().Status()
	status["restarts"] = s.restarts.Load()
	status["total_dropped"] = s.dropped.Load() + status["dropped"].(uint64)
	if retry := s.retryAt.Load(); retry != 0 {
		status["recovery_at_ms"] = retry
	}
	return status
}

// reset must clear transient quote and incomplete bucket state but retain
// persisted history, candle engine and monotonic chart sequence.
func (s *SharedResearchSupervisor) Run(ctx context.Context, source upstox.OptionContractSource, token, underlying string, wing, fullWing int, reset func() upstox.ResearchSink, onError func(error)) error {
	if reset == nil {
		return errors.New("shared research supervisor requires a sink factory")
	}
	return s.run(ctx, source, token, underlying, wing, fullWing, reset, onError, 15*time.Second, 2*time.Minute)
}

func (s *SharedResearchSupervisor) run(ctx context.Context, source upstox.OptionContractSource, token, underlying string, wing, fullWing int, reset func() upstox.ResearchSink, onError func(error), minBackoff, maxBackoff time.Duration) error {
	backoff := minBackoff
	for {
		worker := s.worker.Load()
		started := time.Now()
		err := worker.Run(ctx, source, token, underlying, wing, fullWing, reset())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if onError != nil {
			onError(err)
		}
		// A failed durable prefix cannot be repaired by rotating a mailbox.
		// Stop retrying until the owner performs canonical replay.
		if errors.Is(err, ErrTickFlowRecoveryRequired) {
			return err
		}
		if time.Since(started) >= 2*time.Minute {
			backoff = minBackoff
		}
		s.retryAt.Store(time.Now().Add(backoff).UnixMilli())
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.retryAt.Store(0)
			return ctx.Err()
		case <-timer.C:
		}
		s.dropped.Add(worker.drops.Load())
		s.worker.Store(s.newWorker())
		s.restarts.Add(1)
		s.retryAt.Store(0)
		backoff = min(backoff*2, maxBackoff)
	}
}
