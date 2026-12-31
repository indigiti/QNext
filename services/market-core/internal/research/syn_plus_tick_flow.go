package research

import (
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

const tickFlowBatchSize = 64

// ErrTickFlowRecoveryRequired marks an ambiguous durable or publication prefix.
// A fresh worker alone cannot safely resume this prefix.
var ErrTickFlowRecoveryRequired = errors.New("SYN+ canonical replay required")

// ErrTickFlowRestartRequired identifies an I/O or publication failure for which
// a supervised process restart can attempt replay. Capacity exhaustion and
// invalid observations must not cause a restart loop.
var ErrTickFlowRestartRequired = errors.New("SYN+ supervised replay restart required")

// Tick flow shares the existing collector and candle pipeline. Only compact
// synthetic price observations are journaled, never raw option frames. A
// bounded group commit precedes publication of every accepted observation.
func (c *SynPlusCollector) observeTickFlow(update ResearchStateUpdate) error {
	if c.tickFailure != nil {
		return c.tickFailure
	}
	if update.SourceMS <= c.cfg.TickFlowStartAfter.UnixMilli() || update.SourceMS < c.tickLast.SnapshotAtMS || update.SourceMS < c.tickLastFrame || update.SourceTime.After(time.Now().Add(2*time.Second)) {
		c.tickLate++
		return nil
	}
	c.tickLastFrame = update.SourceMS
	plan := update.Plan
	if !candle.InInstrumentSession(c.cfg.InstrumentID, update.SourceTime) || marketcalendar.IndexExpiryClosed(update.SourceTime, plan.CurrentExpiry) {
		clear(c.legs)
		c.spot = 0
		c.lastSource = 0
		c.tickPlan = upstox.ResearchPlan{}
		return c.flushTickFlow()
	}
	// A quiet overnight feed may deliver no closing frame. Reset live
	// inputs on the next Indian civil day even if the expiry is unchanged.
	if c.lastSource > 0 && indianTickDay(time.UnixMilli(c.lastSource)) != indianTickDay(update.SourceTime) {
		clear(c.legs)
		c.spot = 0
		c.lastSource = 0
	}
	if c.tickPlan.CurrentExpiry != plan.CurrentExpiry {
		clear(c.legs)
		c.lastSource = 0
	}
	c.tickPlan = plan
	for key := range c.legs {
		contract, selected := plan.Contracts[key]
		if !selected || contract.Expiry != plan.CurrentExpiry {
			delete(c.legs, key)
		}
	}
	if update.SpotUpdated && update.Spot > 0 {
		c.spot = update.Spot
	}
	relevant := false
	for key, entry := range update.Updates {
		contract, selected := plan.Contracts[key]
		if !selected || contract.Expiry != plan.CurrentExpiry {
			continue
		}
		c.legs[key] = captureSynPlusLeg(entry.State, entry.UpdatedAt)
		relevant = true
	}
	if relevant {
		c.lastSource = update.SourceMS
		return c.queueTickSnapshot(c.evaluate(plan, update.SourceTime, update.SourceMS))
	}
	return nil
}

// AdvanceResearchClock runs on the existing research worker, not a competing
// price writer. A quiet second can be sampled only from still-fresh legs.
// The bounded event-time delay gives queued provider frames priority.
func (c *SynPlusCollector) AdvanceResearchClock(now time.Time, sample bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.cfg.TickFlow || c.closed {
		return nil
	}
	if c.tickFailure != nil {
		return c.tickFailure
	}
	at := now.UTC().Add(-500 * time.Millisecond).Truncate(time.Second)
	if sample && c.tickPlan.CurrentExpiry != "" && c.lastSource > 0 &&
		at.UnixMilli() > c.tickLast.SnapshotAtMS && at.UnixMilli() > c.lastSource &&
		candle.InInstrumentSession(c.cfg.InstrumentID, at) && !marketcalendar.IndexExpiryClosed(at, c.tickPlan.CurrentExpiry) {
		if err := c.queueTickSnapshot(c.evaluate(c.tickPlan, at, c.lastSource)); err != nil {
			return err
		}
	}
	if err := c.flushTickFlow(); err != nil {
		return err
	}
	if sample && c.cfg.OnClockChecked != nil && at.UnixMilli() > c.tickLastFrame {
		// No queued frames remain. Seal only the event-time prefix; a
		// later frame older than this boundary is counted as late.
		if err := c.cfg.OnClockChecked(at); err != nil {
			c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, ErrTickFlowRestartRequired, err)
			return c.tickFailure
		}
		c.tickLastFrame = at.UnixMilli()
		c.tickClockMS = c.tickLastFrame
	}
	return nil
}

func indianTickDay(at time.Time) string {
	return at.UTC().Add(330 * time.Minute).Format("2006-01-02")
}

func (c *SynPlusCollector) queueTickSnapshot(snapshot SynPlusSnapshot) error {
	c.tickEvaluated = snapshot.SnapshotAtMS
	if snapshot.Quality != "GOOD" || snapshot.Value <= 0 || math.IsNaN(snapshot.Value) || math.IsInf(snapshot.Value, 0) {
		c.tickRejected++
		return nil
	}
	if snapshot.SnapshotAtMS < c.tickLast.SnapshotAtMS {
		c.tickLate++
		return nil
	}
	snapshot.TickOrdinal = 1
	if snapshot.SnapshotAtMS == c.tickLast.SnapshotAtMS {
		snapshot.TickOrdinal = c.tickLast.TickOrdinal + 1
		if snapshot.TickOrdinal == 0 {
			c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, errors.New("SYN+ tick ordinal overflow"))
			return c.tickFailure
		}
	}
	// Keep every distinct price observation, including same-ms changes.
	// Suppress unchanged observations only within the same second.
	if snapshot.Value == c.tickLast.Value && snapshot.Expiry == c.tickLast.Expiry &&
		snapshot.SnapshotAtMS/1000 == c.tickLast.SnapshotAtMS/1000 {
		return nil
	}
	snapshot.Candidates = nil
	if len(c.tickPending) > 0 && time.UnixMilli(c.tickPending[0].SnapshotAtMS).UTC().Truncate(24*time.Hour) != time.UnixMilli(snapshot.SnapshotAtMS).UTC().Truncate(24*time.Hour) {
		if err := c.flushTickFlow(); err != nil {
			return err
		}
	}
	day := time.UnixMilli(snapshot.SnapshotAtMS).UTC().Truncate(24 * time.Hour)
	if day != c.tickDay {
		c.tickDay = day
		c.tickCount = 0
		c.tickBytes = 0
	}
	if c.tickCount >= MaxSynPlusReplayObservations {
		c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, errors.New("SYN+ daily recovery observation budget exhausted"))
		return c.tickFailure
	}
	c.tickCount++
	c.tickLast = snapshot
	c.tickPending = append(c.tickPending, snapshot)
	if len(c.tickPending) >= tickFlowBatchSize {
		return c.flushTickFlow()
	}
	return nil
}

// Omit zero-valued pricing counters on disk only. Existing JSON readers
// restore omitted integer fields to zero; the live snapshot remains intact.
type compactTickJournalRecord struct {
	SynPlusSnapshot
	MidLegs int `json:"mid_legs,omitempty"`
	LTPLegs int `json:"ltp_legs,omitempty"`
}

func (c *SynPlusCollector) flushTickFlow() error {
	if c.tickFailure != nil {
		return c.tickFailure
	}
	if len(c.tickPending) == 0 {
		return nil
	}
	buffer := &c.encodeScratch
	buffer.Reset()
	defer releaseResearchBuffer(buffer)
	encoder := json.NewEncoder(buffer)
	for _, snapshot := range c.tickPending {
		if err := encoder.Encode(compactTickJournalRecord{SynPlusSnapshot: snapshot, MidLegs: snapshot.MidLegs, LTPLegs: snapshot.LTPLegs}); err != nil {
			c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, err)
			return c.tickFailure
		}
	}
	at := time.UnixMilli(c.tickPending[0].SnapshotAtMS).UTC()
	path := filepath.Join("research", "synthetic", "1s", at.Format("2006"), at.Format("01"), at.Format("2006-01-02")+".jsonl")
	if c.tickBytes+int64(buffer.Len()) > MaxSynPlusReplayBytes {
		c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, errors.New("SYN+ daily recovery byte budget exhausted"))
		return c.tickFailure
	}
	if err := c.store.Append(path, buffer.Bytes()); err != nil {
		c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, ErrTickFlowRestartRequired, err)
		return c.tickFailure
	}
	c.tickBytes += int64(buffer.Len())
	for _, snapshot := range c.tickPending {
		if err := c.publishSnapshot(snapshot); err != nil {
			// The durable batch must be replayed before further live writes.
			c.tickFailure = errors.Join(ErrTickFlowRecoveryRequired, ErrTickFlowRestartRequired, err)
			return c.tickFailure
		}
	}
	c.tickPending = c.tickPending[:0]
	return nil
}

func (c *SynPlusCollector) TickFlowStatus() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]any{"enabled": c.cfg.TickFlow, "pending": len(c.tickPending),
		"late_frames": c.tickLate, "last_price_ms": c.tickLast.SnapshotAtMS, "daily_observations": c.tickCount,
		"rejected_observations": c.tickRejected, "last_evaluated_ms": c.tickEvaluated, "sealed_through_ms": c.tickClockMS,
		"journal_bytes": c.tickBytes, "failed": c.tickFailure != nil, "recovery_required": errors.Is(c.tickFailure, ErrTickFlowRecoveryRequired)}
}
