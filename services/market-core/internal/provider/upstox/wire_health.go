package upstox

import (
	"strings"
	"sync/atomic"
	"time"
)

// WireHealth contains bounded process-local observations, not inferred
// exchange availability. No provider URL or credentials are retained.
type WireHealth struct {
	stage         atomic.Pointer[string]
	sessions      atomic.Uint64
	frames        atomic.Uint64
	decoded       atomic.Uint64
	ticks         atomic.Uint64
	lastFrame     atomic.Int64
	lastDecoded   atomic.Int64
	lastTick      atomic.Int64
	subscriptions atomic.Int64
	httpStatus    atomic.Int64
	active        atomic.Bool
	modeCounts    atomic.Pointer[map[SubscriptionMode]int]
}

func (h *WireHealth) mark(stage string) {
	if h != nil {
		if previous := h.stage.Load(); previous != nil && *previous == stage {
			return
		}
		h.stage.Store(&stage)
	}
}

func (h *WireHealth) disconnected() {
	if h == nil {
		return
	}
	if stage := h.stage.Load(); stage != nil && strings.HasSuffix(*stage, "_FAILED") {
		return
	}
	h.mark("DISCONNECTED")
}

func (h *WireHealth) Snapshot() map[string]any {
	if h == nil {
		return nil
	}
	stage := "NOT_STARTED"
	if value := h.stage.Load(); value != nil {
		stage = *value
	}
	return map[string]any{
		"stage": stage, "sessions": h.sessions.Load(), "frames": h.frames.Load(),
		"decoded": h.decoded.Load(), "ticks": h.ticks.Load(),
		"last_frame_ms": h.lastFrame.Load(), "last_decoded_ms": h.lastDecoded.Load(),
		"last_tick_ms": h.lastTick.Load(), "subscriptions": h.subscriptions.Load(),
		"http_status": h.httpStatus.Load(), "active": h.active.Load(),
		"subscription_mode_counts": h.subscriptionModeCounts(),
	}
}

func (h *WireHealth) frame() {
	if h != nil {
		h.frames.Add(1)
		h.lastFrame.Store(time.Now().UnixMilli())
	}
}

func (h *WireHealth) decode() {
	if h != nil {
		h.decoded.Add(1)
		h.lastDecoded.Store(time.Now().UnixMilli())
	}
}

func (h *WireHealth) tick() {
	if h != nil {
		h.ticks.Add(1)
		h.lastTick.Store(time.Now().UnixMilli())
	}
}

func (h *WireHealth) subscriptionModeCounts() map[SubscriptionMode]int {
	if counts := h.modeCounts.Load(); counts != nil {
		return *counts
	}
	return nil
}

func (h *WireHealth) observeSubscriptions(applied map[string]SubscriptionMode) {
	if h == nil {
		return
	}
	counts := make(map[SubscriptionMode]int)
	for _, mode := range applied {
		counts[mode]++
	}
	h.modeCounts.Store(&counts)
	h.subscriptions.Store(int64(len(applied)))
}
