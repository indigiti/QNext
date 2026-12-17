package history

import (
	"sync/atomic"
	"time"
)

// Fixed-size, process-local timings across all writers sharing this Store.
// Stages may nest (e.g. replay contains scan and sync); do not sum them.
const (
	stageRetention = iota
	stageStripe
	stageDependency
	stageFileLock
	stageWrite
	stageSync
	stageAdmissionLock
	stageReplayScan
	stageAncestorSync
	stageAdmit
	stageReplay
	stageCount
)

var persistenceStageNames = [stageCount]string{
	"retention_lock", "stripe_lock", "dependency_check", "file_lock",
	"write", "file_sync", "admission_lock", "replay_scan_including_lock",
	"ancestor_sync", "journal_admit", "journal_replay",
}

type stageTiming struct {
	active atomic.Int64
	count  atomic.Uint64
	micros atomic.Uint64
}

func (s *stageTiming) begin() time.Time {
	s.active.Add(1)
	return time.Now()
}

func (s *stageTiming) end(start time.Time) {
	s.micros.Add(uint64(time.Since(start).Microseconds()))
	s.count.Add(1)
	s.active.Add(-1)
}

type persistenceStages [stageCount]stageTiming

func (s *persistenceStages) start(stage int) time.Time {
	if s == nil {
		return time.Time{}
	}
	return s[stage].begin()
}

func (s *persistenceStages) finish(stage int, start time.Time) {
	if s != nil {
		s[stage].end(start)
	}
}

type stageSample struct {
	Active  int64  `json:"active"`
	Count   uint64 `json:"count"`
	TotalUS uint64 `json:"total_us"`
}

func (s *persistenceStages) snapshot() map[string]stageSample {
	out := make(map[string]stageSample, stageCount)
	for i, name := range persistenceStageNames {
		out[name] = stageSample{s[i].active.Load(), s[i].count.Load(), s[i].micros.Load()}
	}
	return out
}
