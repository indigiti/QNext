package history

import (
	"math/bits"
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

const persistenceLatencyBucketCount = 64

var persistenceStageNames = [stageCount]string{
	"retention_lock", "stripe_lock", "dependency_check", "file_lock",
	"write", "file_sync", "admission_lock", "replay_scan_including_lock",
	"ancestor_sync", "journal_admit", "journal_replay",
}

type stageTiming struct {
	active         atomic.Int64
	count          atomic.Uint64
	micros         atomic.Uint64
	maxMicros      atomic.Uint64
	latencyBuckets [persistenceLatencyBucketCount]atomic.Uint64
}

func (s *stageTiming) begin() time.Time {
	s.active.Add(1)
	return time.Now()
}

func (s *stageTiming) end(start time.Time) {
	elapsedUS := uint64(time.Since(start).Microseconds())
	s.micros.Add(elapsedUS)
	s.count.Add(1)
	s.recordLatency(elapsedUS)
	s.active.Add(-1)
}

func (s *stageTiming) recordLatency(elapsedUS uint64) {
	bucket := bits.Len64(elapsedUS)
	if bucket >= persistenceLatencyBucketCount {
		bucket = persistenceLatencyBucketCount - 1
	}
	s.latencyBuckets[bucket].Add(1)

	for previous := s.maxMicros.Load(); elapsedUS > previous; previous = s.maxMicros.Load() {
		if s.maxMicros.CompareAndSwap(previous, elapsedUS) {
			break
		}
	}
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
	P50US   uint64 `json:"p50_us_estimate"`
	P95US   uint64 `json:"p95_us_estimate"`
	P99US   uint64 `json:"p99_us_estimate"`
	MaxUS   uint64 `json:"max_us"`
}

func (s *stageTiming) snapshot() stageSample {
	sample := stageSample{
		Active:  s.active.Load(),
		Count:   s.count.Load(),
		TotalUS: s.micros.Load(),
		MaxUS:   s.maxMicros.Load(),
	}

	// Logarithmic buckets bound memory and update cost. Percentiles are the
	// upper bound of the selected bucket, estimated since process startup.
	var observed uint64
	for index := range s.latencyBuckets {
		observed += s.latencyBuckets[index].Load()
	}
	sample.P50US = s.percentileUS(observed, 50)
	sample.P95US = s.percentileUS(observed, 95)
	sample.P99US = s.percentileUS(observed, 99)
	return sample
}

func (s *stageTiming) percentileUS(observed uint64, percentile uint64) uint64 {
	if observed == 0 {
		return 0
	}
	rank := (observed*percentile + 99) / 100
	var cumulative uint64
	for index := range s.latencyBuckets {
		cumulative += s.latencyBuckets[index].Load()
		if cumulative >= rank {
			if index == 0 {
				return 1 // durations of zero or one microsecond
			}
			if index >= persistenceLatencyBucketCount-1 {
				return s.maxMicros.Load()
			}
			return (uint64(1) << index) - 1
		}
	}
	return s.maxMicros.Load()
}

func (s *persistenceStages) snapshot() map[string]stageSample {
	out := make(map[string]stageSample, stageCount)
	for i, name := range persistenceStageNames {
		out[name] = s[i].snapshot()
	}
	return out
}
