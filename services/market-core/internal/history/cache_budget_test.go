package history

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestCurrentDayBudgetEvictsDurableSeriesAndRehydrates(t *testing.T) {
	store := New(t.TempDir())
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return at }
	store.EnableCurrentDayCacheBudget(2, 2)
	first := testBar(at, 100, 0)
	for _, id := range []string{"NSE:NIFTY50", "BSE:SENSEX", "QNEXT:NIFTY-SYN"} {
		bar := first
		bar.InstrumentID = id
		if err := store.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
	}
	if stats := store.CacheStats(); stats.Bars > 2 || stats.Streams > 2 || stats.Evictions == 0 {
		t.Fatalf("cache budget failed: %+v", stats)
	}
	bars, err := store.LoadDay(first.InstrumentID, first.Timeframe, at)
	if err != nil || len(bars) != 1 || bars[0].Close != first.Close {
		t.Fatalf("eviction lost durable history: %+v %v", bars, err)
	}
}

func TestCurrentDayBudgetPinsQueuedFinals(t *testing.T) {
	store := New(t.TempDir())
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return at }
	store.EnableCurrentDayCacheBudget(1, 1)
	writer := NewAsyncWriter(store, 4)
	entered, release := make(chan struct{}), make(chan struct{})
	writer.writeFn = func(bar domain.Bar) error {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
		return store.appendBarDisk(bar)
	}
	first := testBar(at, 100, 0)
	if err := writer.AppendBar(first); err != nil {
		t.Fatal(err)
	}
	<-entered
	second := first
	second.InstrumentID = "BSE:SENSEX"
	if err := writer.AppendBar(second); err != nil {
		close(release)
		t.Fatal(err)
	}
	bars, err := store.LoadDay(first.InstrumentID, first.Timeframe, at)
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if closeErr := writer.Close(ctx); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || len(bars) != 1 || bars[0].Close != first.Close {
		t.Fatalf("pending final disappeared under pressure: %+v %v", bars, err)
	}
	if stats := store.CacheStats(); stats.Streams > 1 || stats.Bars > 1 {
		t.Fatalf("cache did not recover budget after durability: %+v", stats)
	}
}

func TestCurrentDayHydrationCannotRewindAfterMidnight(t *testing.T) {
	for _, bounded := range []bool{false, true} {
		store := New(t.TempDir())
		at := time.Date(2026, 12, 10, 23, 59, 0, 0, time.UTC)
		var clock atomic.Int64
		clock.Store(at.UnixNano())
		store.cache.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
		if bounded {
			store.EnableCurrentDayCacheBudget(4, 4)
		}
		old := testBar(at, 100, 0)
		if err := store.AppendBar(old); err != nil {
			t.Fatal(err)
		}
		// Hold the physical stripe so the old read is in flight while a
		// new-day final becomes resident, but is not yet on disk.
		lock := store.diskLock(store.dayPath(old.InstrumentID, old.Timeframe, at))
		lock.Lock()
		done := make(chan error, 1)
		go func() {
			bars, err := store.loadCurrentDay(old.InstrumentID, old.Timeframe, at)
			if err == nil && (len(bars) != 1 || bars[0].Close != old.Close) {
				t.Errorf("old day lost during rollover: %+v", bars)
			}
			done <- err
		}()
		deadline := time.Now().Add(time.Second)
		for store.cache.misses.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if store.cache.misses.Load() == 0 {
			lock.Unlock()
			t.Fatal("old hydration did not start")
		}
		next := at.Add(2 * time.Minute)
		clock.Store(next.UnixNano())
		live := testBar(next, 200, 0)
		store.observeBarWithPin(live, bounded)
		lock.Unlock()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if stats := store.CacheStats(); stats.Day != next.Format("2006-01-02") || stats.Bars != 1 {
			t.Fatalf("old hydration rewound cache: %+v", stats)
		}
		bars, err := store.LoadDay(live.InstrumentID, live.Timeframe, next)
		if err != nil || len(bars) != 1 || bars[0].Close != live.Close {
			t.Fatalf("new-day accepted final lost: %+v %v", bars, err)
		}
	}
}
