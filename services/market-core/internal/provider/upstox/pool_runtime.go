package upstox

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// PoolRunner is an opt-in coordinator for one owner union and independent
// socket sessions. The default deployment still uses WireClient directly.
// Each slot has its own supervisor; normalization and delivery stay serialized.
type PoolRunner struct {
	Wire            *WireClient
	Policy          PoolPolicy
	Recovery        GapRecovery
	OnRecoveryError func(error)
	MinBackoff      time.Duration
	MaxBackoff      time.Duration

	state atomic.Pointer[poolState]
}

type poolSlot struct {
	health   *WireHealth
	target   SharedSubscriptionDemand
	reserved map[string]uint8
	applied  map[string]SubscriptionMode
	updates  chan struct{}
	repairs  chan SubscriptionRequest
	cancel   context.CancelFunc
	done     chan struct{}
	retiring bool
}

type poolState struct {
	mu          sync.Mutex
	frameMu     sync.Mutex
	slots       []*poolSlot
	wake        chan struct{}
	rejected    string
	desiredKeys int
	repairDrops uint64
	stopped     bool
}

func (s *poolState) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *poolState) cleanFinished() {
	for _, slot := range s.slots {
		if slot.done == nil {
			continue
		}
		select {
		case <-slot.done:
			slot.done = nil
			slot.cancel = nil
			slot.retiring = false
			slot.target = SharedSubscriptionDemand{}
			slot.reserved = nil
			slot.applied = nil
		default:
		}
	}
}

func (p *PoolRunner) Run(ctx context.Context, token string, request SubscriptionRequest, onTick func(domain.Tick) error) error {
	if p.Wire == nil || p.Wire.SharedDemand == nil || onTick == nil {
		return errors.New("pooled Upstox requires shared demand and a tick sink")
	}
	if _, err := PlanSharedPool(p.Policy, SharedSubscriptionDemand{}, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &poolState{
		slots: make([]*poolSlot, p.Policy.MaxConnections),
		wake:  make(chan struct{}, 1),
	}
	for i := range s.slots {
		s.slots[i] = &poolSlot{health: &WireHealth{}}
	}
	p.state.Store(s)
	defer func() {
		cancel()
		for _, slot := range s.slots {
			if slot.done != nil {
				<-slot.done
			}
		}
		s.mu.Lock()
		s.cleanFinished()
		s.stopped = true
		s.mu.Unlock()
	}()

	var recovery GapRecovery
	if p.Recovery != nil {
		recovery = &serializedPoolRecovery{inner: p.Recovery, gate: make(chan struct{}, 1)}
	}
	refresh := func() {
		demand := p.Wire.SharedDemand()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.cleanFinished()
		if ctx.Err() != nil {
			return
		}
		effective, err := demand.Effective()
		s.desiredKeys = len(effective)
		if err != nil {
			s.rejected = "invalid shared demand"
			return
		}
		previous := make(PoolPlan)
		for i, slot := range s.slots {
			for key := range slot.reserved {
				previous[key] = i
			}
		}
		plan, err := PlanSharedPool(p.Policy, demand, previous)
		if err != nil {
			s.rejected = err.Error()
			return
		}
		for key, i := range plan {
			if len(s.slots[i].reserved) >= 2*p.Policy.KeysPerConnection && s.slots[i].reserved[key] == 0 {
				s.rejected = "waiting for bounded pending subscriptions to reconcile"
				return
			}
			// Never move a key until its previous writer has completed an
			// unsubscribe or closed its socket. Pending writes also reserve it.
			if old, exists := previous[key]; exists && old != i {
				s.rejected = "waiting for previous socket to release instrument"
				return
			}
			if s.slots[i].retiring {
				s.rejected = "waiting for retiring socket to close"
				return
			}
		}
		targets := make([]SharedSubscriptionDemand, len(s.slots))
		for i := range targets {
			targets[i] = SharedSubscriptionDemand{
				Production: make(map[string]SubscriptionMode),
				Research:   make(map[string]SubscriptionMode),
			}
		}
		for key, i := range plan {
			if mode, ok := demand.Production[key]; ok {
				targets[i].Production[key] = mode
			}
			if mode, ok := demand.Research[key]; ok {
				targets[i].Research[key] = mode
			}
		}
		for i, slot := range s.slots {
			pending := len(slot.reserved)
			target, _ := targets[i].Effective()
			for key := range target {
				if slot.reserved[key] == 0 {
					pending++
				}
			}
			if pending > 2*p.Policy.KeysPerConnection {
				s.rejected = "waiting for bounded pending subscriptions to reconcile"
				return
			}
		}
		// The provider quota is account-wide. During cross-socket rotation
		// old and new requests can overlap; remove obsolete keys first if
		// the worst-case in-flight modes would exceed the allowed budget.
		if err := validatePoolCounts(p.Policy, pendingPoolCounts(s.slots, effective)); err != nil {
			s.rejected = "waiting for account-level subscription release"
			p.applyTargets(ctx, s, releasePoolTargets(s.slots, demand, effective), token, request, recovery, onTick)
			return
		}
		s.rejected = ""
		p.applyTargets(ctx, s, targets, token, request, recovery, onTick)
	}

	refresh()
	updates := p.Wire.SubscriptionUpdates
	demandUpdates := p.Wire.DemandUpdates
	// Retry a temporarily rejected assignment even if a provider callback
	// was coalesced. The normal one-socket path has no polling overhead.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.wake:
			refresh()
		case <-ticker.C:
			s.mu.Lock()
			retry := s.rejected != ""
			s.mu.Unlock()
			if retry {
				refresh()
			}
		case _, ok := <-demandUpdates:
			if !ok {
				demandUpdates = nil
				continue
			}
			refresh()
		case update, ok := <-updates:
			if !ok {
				updates = nil
				continue
			}
			refresh()
			if update.Method == MethodChangeMode {
				s.routeRepair(update)
			}
		}
	}
}

func poolModeBit(mode SubscriptionMode) uint8 {
	return uint8(1) << subscriptionModeRank(mode)
}

// Account conservatively for all modes that a writer may have applied or
// may be applying, including a mode change that is not yet locally complete.
func pendingPoolCounts(slots []*poolSlot, desired map[string]SubscriptionMode) map[SubscriptionMode]int {
	pending := make(map[string]uint8, len(desired))
	for _, slot := range slots {
		for key, modes := range slot.reserved {
			pending[key] |= modes
		}
	}
	for key, mode := range desired {
		pending[key] |= poolModeBit(mode)
	}
	counts := make(map[SubscriptionMode]int)
	for _, modes := range pending {
		for _, mode := range []SubscriptionMode{ModeLTPC, ModeOptionGreeks, ModeFull, ModeFullD30} {
			if modes&poolModeBit(mode) != 0 {
				counts[mode]++
			}
		}
	}
	return counts
}

// A release-only transition never opens a socket or changes a mode. Keys
// whose mode must change are released only when required by the quota gate.
func releasePoolTargets(slots []*poolSlot, demand SharedSubscriptionDemand, desired map[string]SubscriptionMode) []SharedSubscriptionDemand {
	targets := make([]SharedSubscriptionDemand, len(slots))
	for i, slot := range slots {
		current, _ := slot.target.Effective()
		target := SharedSubscriptionDemand{
			Production: make(map[string]SubscriptionMode),
			Research:   make(map[string]SubscriptionMode),
		}
		for key, mode := range current {
			if desired[key] != mode {
				continue
			}
			if value, ok := demand.Production[key]; ok {
				target.Production[key] = value
			}
			if value, ok := demand.Research[key]; ok {
				target.Research[key] = value
			}
		}
		targets[i] = target
	}
	return targets
}

// applyTargets is called only by the coordinator with s.mu held.
func (p *PoolRunner) applyTargets(ctx context.Context, s *poolState, targets []SharedSubscriptionDemand, token string, request SubscriptionRequest, recovery GapRecovery, onTick func(domain.Tick) error) {
	for i, slot := range s.slots {
		target := targets[i]
		if maps.Equal(slot.target.Production, target.Production) && maps.Equal(slot.target.Research, target.Research) {
			continue
		}
		slot.target = target
		desired, _ := target.Effective()
		if len(desired) == 0 {
			if slot.cancel != nil {
				slot.retiring = true
				slot.cancel()
			}
			continue
		}
		if slot.reserved == nil {
			slot.reserved = make(map[string]uint8)
		}
		for key, mode := range desired {
			slot.reserved[key] |= poolModeBit(mode)
		}
		if slot.done == nil {
			p.startSlot(ctx, s, slot, i, token, request, recovery, onTick)
		} else {
			select {
			case slot.updates <- struct{}{}:
			default:
			}
		}
	}
}

func (s *poolState) routeRepair(update SubscriptionRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, slot := range s.slots {
		if slot.done == nil || slot.retiring {
			continue
		}
		desired, _ := slot.target.Effective()
		var keys []string
		for _, key := range update.Data.InstrumentKeys {
			if desired[key] == update.Data.Mode {
				keys = append(keys, key)
			}
		}
		if len(keys) == 0 {
			continue
		}
		routed := update
		routed.Data.InstrumentKeys = keys
		select {
		case slot.repairs <- routed:
		default:
			s.repairDrops++
		}
	}
}

// startSlot is called with s.mu held. All maps published as target or applied
// are immutable. Only the slot's single writer reports completed requests.
func (p *PoolRunner) startSlot(ctx context.Context, s *poolState, slot *poolSlot, index int, token string, request SubscriptionRequest, recovery GapRecovery, onTick func(domain.Tick) error) {
	ctx, cancel := context.WithCancel(ctx)
	slot.cancel = cancel
	slot.done = make(chan struct{})
	slot.updates = make(chan struct{}, 1)
	slot.repairs = make(chan SubscriptionRequest, 32)
	done := slot.done
	wire := *p.Wire
	wire.Health = slot.health
	wire.frameMu = &s.frameMu
	wire.writeTimeout = 10 * time.Second
	wire.DemandUpdates = slot.updates
	wire.SubscriptionUpdates = slot.repairs
	wire.SharedDemand = func() SharedSubscriptionDemand {
		s.mu.Lock()
		defer s.mu.Unlock()
		return slot.target
	}
	wire.onApplied = func(applied map[string]SubscriptionMode) {
		s.mu.Lock()
		slot.applied = applied
		desired, _ := slot.target.Effective()
		if maps.Equal(applied, desired) {
			// No newer target is pending. All superseded keys are safe to
			// release after the serialized writer completed its requests.
			slot.reserved = make(map[string]uint8, len(desired))
			for key, mode := range desired {
				slot.reserved[key] |= poolModeBit(mode)
			}
		}
		s.mu.Unlock()
		s.signal()
	}
	wire.onClosed = func() {
		s.mu.Lock()
		slot.applied = nil
		desired, _ := slot.target.Effective()
		slot.reserved = make(map[string]uint8, len(desired))
		for key, mode := range desired {
			slot.reserved[key] = poolModeBit(mode)
		}
		s.mu.Unlock()
		s.signal()
	}
	request.GUID = fmt.Sprintf("%s-pool-%d", request.GUID, index)
	snapshotRequest := func() SubscriptionRequest {
		demand := wire.SharedDemand()
		keys := make([]string, 0, len(demand.Production))
		for key := range demand.Production {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		snapshot := request
		snapshot.Data.InstrumentKeys = keys
		return snapshot
	}
	supervisor := &Supervisor{
		Runner: &wire, Recovery: recovery,
		MinBackoff: p.MinBackoff, MaxBackoff: p.MaxBackoff,
		OnRecoveryError:  p.OnRecoveryError,
		RequestSnapshot:  snapshotRequest,
		RecoverySnapshot: snapshotRequest,
	}
	go func() {
		defer func() {
			close(done)
			s.signal()
		}()
		_ = supervisor.Run(ctx, token, request, onTick)
	}()
}

type serializedPoolRecovery struct {
	gate  chan struct{}
	inner GapRecovery
}

func (r *serializedPoolRecovery) Recover(ctx context.Context, request RecoveryRequest) error {
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.inner.Recover(ctx, request)
}

// Snapshot reports socket-local evidence, not inferred provider health.
// Applied keys means subscription requests written, not exchange confirmation.
func (p *PoolRunner) Snapshot() map[string]any {
	s := p.state.Load()
	if s == nil {
		return map[string]any{"stage": "NOT_STARTED", "pool": true}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slots := make([]map[string]any, 0, len(s.slots))
	var active, desired, applied int
	modeCounts := make(map[SubscriptionMode]int)
	var sessions, frames, decoded, ticks uint64
	var lastFrame, lastDecoded, lastTick int64
	for i, slot := range s.slots {
		h := slot.health
		sessions += h.sessions.Load()
		frames += h.frames.Load()
		decoded += h.decoded.Load()
		ticks += h.ticks.Load()
		lastFrame = max(lastFrame, h.lastFrame.Load())
		lastDecoded = max(lastDecoded, h.lastDecoded.Load())
		lastTick = max(lastTick, h.lastTick.Load())
		if slot.done == nil {
			continue
		}
		item := h.Snapshot()
		item["slot"] = i + 1
		item["retiring"] = slot.retiring
		target, _ := slot.target.Effective()
		item["desired_keys"] = len(target)
		item["subscriptions"] = len(slot.applied)
		slots = append(slots, item)
		if h.active.Load() {
			active++
		}
		if len(target) != 0 {
			desired++
		}
		applied += len(slot.applied)
		for _, mode := range slot.applied {
			modeCounts[mode]++
		}
	}
	stage := "WAITING"
	if s.stopped {
		stage = "STOPPED"
	} else if s.rejected != "" || (desired > 0 && (active != desired || applied != s.desiredKeys)) {
		stage = "DEGRADED"
	} else if active > 0 {
		stage = "CONNECTED"
	}
	return map[string]any{
		"stage": stage, "pool": true, "max_connections": p.Policy.MaxConnections,
		"active_connections": active, "desired_connections": desired,
		"desired_keys": s.desiredKeys, "subscriptions": applied, "subscription_mode_counts": modeCounts,
		"plan_error": s.rejected, "repair_drops": s.repairDrops, "slots": slots,
		"sessions": sessions, "frames": frames, "decoded": decoded, "ticks": ticks,
		"last_frame_ms": lastFrame, "last_decoded_ms": lastDecoded, "last_tick_ms": lastTick,
	}
}
