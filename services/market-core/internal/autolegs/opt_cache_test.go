package autolegs

import (
	"fmt"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestUnrelatedTicksDoNotGrowWarmCache(t *testing.T) {
	m := &Manager{
		active:       true,
		latestTicks:  make(map[string]domain.Tick),
		current:      &generation{warmIDs: map[string]bool{"warm": true}},
		preparingIDs: map[string]bool{"preparing": true},
	}
	at := time.Unix(1700000000, 0)
	for i := 0; i < 10000; i++ {
		if _, _, err := m.Apply(domain.Tick{InstrumentID: fmt.Sprint(i), Price: 100, EventTime: at}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"warm", "preparing"} {
		if _, _, err := m.Apply(domain.Tick{InstrumentID: id, Price: 100, EventTime: at}); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.latestTicks) != 2 {
		t.Fatalf("cache size=%d, want two relevant legs", len(m.latestTicks))
	}
	m.mu.Lock()
	m.preparingIDs = nil
	m.pruneTicksLocked()
	m.mu.Unlock()
	if len(m.latestTicks) != 1 {
		t.Fatal("retired preparation state not removed")
	}
}
