package history

import (
	"context"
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
