package research

import (
	"errors"
	"log"
	"sync"
)

// OptionalResearchLane isolates optional option snapshots from mandatory SYN+
// pricing and recovery. Updates are immutable normalized frames. A bounded
// queue preserves order; overflow or a write failure latches a visible fault
// until service restart. Incomplete optional buckets are never finalized
// after a gap. Mandatory consumers do not depend on this lane's durability.
type OptionalResearchLane struct {
	collector optionalResearchCollector
	queue     chan optionalResearchWork
	done      chan struct{}
	mu        sync.Mutex
	closed    bool
	failure   string
	accepted  uint64
	processed uint64
	discarded uint64
}

type optionalResearchCollector interface {
	ResearchStateConsumer
	ResetLiveState()
	Close() error
}

type optionalResearchWork struct {
	update ResearchStateUpdate
	reset  bool
}

func NewOptionalResearchLane(collector *OptionsCollector) *OptionalResearchLane {
	return newOptionalResearchLane(collector, 128)
}

func newOptionalResearchLane(collector optionalResearchCollector, capacity int) *OptionalResearchLane {
	lane := &OptionalResearchLane{
		collector: collector,
		queue:     make(chan optionalResearchWork, capacity),
		done:      make(chan struct{}),
	}
	go lane.run()
	return lane
}

func (l *OptionalResearchLane) ObserveState(update ResearchStateUpdate) error {
	l.offer(optionalResearchWork{update: update})
	return nil // optional failures are exposed through Status, not the SYN+ sink
}

func (l *OptionalResearchLane) ResetLiveState() {
	l.offer(optionalResearchWork{reset: true})
}

func (l *OptionalResearchLane) offer(work optionalResearchWork) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.failure != "" {
		if !work.reset {
			l.discarded++
		}
		return
	}
	select {
	case l.queue <- work:
		if !work.reset {
			l.accepted++
		}
	default:
		if !work.reset {
			l.discarded++
		}
		l.failure = "optional research queue overflow; restart required"
	}
}

func (l *OptionalResearchLane) run() {
	defer close(l.done)
	for work := range l.queue {
		l.mu.Lock()
		failed := l.failure != ""
		if failed && !work.reset {
			l.discarded++
		}
		l.mu.Unlock()
		if failed {
			continue
		}
		if work.reset {
			l.collector.ResetLiveState()
			continue
		}
		err := l.collector.ObserveState(work.update)
		l.mu.Lock()
		if err != nil {
			l.discarded++
			if l.failure == "" {
				l.failure = err.Error()
			}
		} else {
			l.processed++
		}
		l.mu.Unlock()
	}
	l.mu.Lock()
	failure := l.failure
	l.mu.Unlock()
	if failure != "" {
		l.collector.ResetLiveState()
	}
	if err := l.collector.Close(); err != nil {
		l.mu.Lock()
		if l.failure == "" {
			l.failure = err.Error()
		}
		l.mu.Unlock()
	}
}

func (l *OptionalResearchLane) Status() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return map[string]any{
		"failed": l.failure != "", "error": l.failure, "closed": l.closed,
		"queued": len(l.queue), "capacity": cap(l.queue),
		"accepted": l.accepted, "processed": l.processed, "discarded": l.discarded,
	}
}

func (l *OptionalResearchLane) Close() error {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.queue)
	}
	l.mu.Unlock()
	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failure != "" {
		log.Printf("optional research recording halted: %s", l.failure)
		return errors.New(l.failure)
	}
	return nil
}
