package history

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func fixedCurrentDay(store *Store, now time.Time) {
	store.cache.now = func() time.Time { return now.UTC() }
}

func TestCurrentDayCacheHydratesOnceThenServesRAM(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	writerStore := New(root)
	fixedCurrentDay(writerStore, now)
	at := time.Date(2026, 9, 30, 3, 45, 0, 0, time.UTC)
	if err := writerStore.AppendBar(testBar(at, 25101, 0)); err != nil {
		t.Fatal(err)
	}

	store := New(root)
	fixedCurrentDay(store, now)
	first, err := store.LoadDay("NSE:NIFTY50", "30s", now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.LoadDay("NSE:NIFTY50", "30s", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || len(second) != 1 || first[0].Close != 25101 || second[0].Close != 25101 {
		t.Fatalf("unexpected cached bars: first=%+v second=%+v", first, second)
	}
	stats := store.CacheStats()
	if stats.DiskLoads != 1 || stats.Misses != 1 || stats.Hits != 1 {
		t.Fatalf("unexpected cache stats: %+v", stats)
	}
}

func TestCurrentDayCacheRefreshesAfterExternalStoreAppend(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 10, 1, 8, 15, 0, 0, time.UTC)
	base := time.Date(2026, 10, 1, 3, 45, 0, 0, time.UTC)
	instrumentID := "QNEXT:NIFTY-SYN+"

	collectorStore := New(root)
	fixedCurrentDay(collectorStore, now)
	firstBar := testBar(base, 25101, 0)
	firstBar.InstrumentID = instrumentID
	if err := collectorStore.AppendBar(firstBar); err != nil {
		t.Fatal(err)
	}

	marketCoreStore := New(root)
	fixedCurrentDay(marketCoreStore, now)
	first, err := marketCoreStore.LoadDay(instrumentID, "30s", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("expected initial SYN+ history, got %+v", first)
	}

	secondBar := testBar(base.Add(30*time.Second), 25102, 0)
	secondBar.InstrumentID = instrumentID
	if err := collectorStore.AppendBar(secondBar); err != nil {
		t.Fatal(err)
	}

	refreshed, err := marketCoreStore.LoadDay(instrumentID, "30s", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(refreshed) != 2 || refreshed[1].OpenTime != secondBar.OpenTime || refreshed[1].Close != secondBar.Close {
		t.Fatalf("market-core cache did not ingest externally persisted SYN+ bar: %+v", refreshed)
	}
	stats := marketCoreStore.CacheStats()
	if stats.DiskLoads != 2 || stats.ExternalRefreshes != 1 {
		t.Fatalf("expected one external cache refresh, got %+v", stats)
	}
}

func TestCurrentDayHydrationPreservesNewerLiveRevision(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	at := time.Date(2026, 9, 30, 3, 45, 0, 0, time.UTC)

	diskStore := New(root)
	fixedCurrentDay(diskStore, now)
	if err := diskStore.AppendBar(testBar(at, 25101, 0)); err != nil {
		t.Fatal(err)
	}

	store := New(root)
	fixedCurrentDay(store, now)
	corrected := testBar(at, 25107, 2)
	store.observeBar(corrected)

	bars, err := store.LoadDay("NSE:NIFTY50", "30s", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 || bars[0].Revision != 2 || bars[0].Close != 25107 {
		t.Fatalf("disk hydration replaced newer live correction: %+v", bars)
	}
}

func TestCurrentDayCacheConcurrentReadersAndAsyncFinals(t *testing.T) {
	store := New(t.TempDir())
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	fixedCurrentDay(store, now)
	writer := NewAsyncWriter(store, 64)

	base := time.Date(2026, 9, 30, 3, 45, 0, 0, time.UTC)
	for i := 0; i < 20; i++ {
		if err := writer.AppendBar(testBar(base.Add(time.Duration(i)*30*time.Second), 25100+float64(i), 0)); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bars, err := store.LoadRange("NSE:NIFTY50", "30s", base, base.Add(20*30*time.Second))
			if err != nil {
				t.Errorf("load range: %v", err)
				return
			}
			if len(bars) != 20 {
				t.Errorf("expected 20 bars, got %d", len(bars))
			}
		}()
	}
	wg.Wait()
	if stats := store.CacheStats(); stats.DiskLoads != 1 {
		t.Fatalf("concurrent readers caused repeated JSONL scans: %+v", stats)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := writer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	stats := writer.Stats()
	if stats.Writes != 20 || stats.Pending != 0 || stats.Errors != 0 {
		t.Fatalf("unexpected persistence stats after drain: %+v", stats)
	}

	restarted := New(store.root)
	fixedCurrentDay(restarted, now)
	bars, err := restarted.LoadRange("NSE:NIFTY50", "30s", base, base.Add(20*30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 20 {
		t.Fatalf("restart recovery expected 20 bars, got %d", len(bars))
	}
}

func TestAsyncWriterReturnsWhileDiskFlushIsBlocked(t *testing.T) {
	store := New(t.TempDir())
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	fixedCurrentDay(store, now)
	writer := NewAsyncWriter(store, 4)

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	writer.writeFn = func(bar domain.Bar) error {
		once.Do(func() { close(started) })
		<-release
		return store.appendBarDisk(bar)
	}

	bar := testBar(time.Date(2026, 9, 30, 3, 45, 0, 0, time.UTC), 25101, 0)
	appendDone := make(chan error, 1)
	go func() { appendDone <- writer.AppendBar(bar) }()

	select {
	case err := <-appendDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("live producer waited for disk persistence")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("background disk writer did not start")
	}
	if stats := writer.Stats(); stats.Pending != 1 || stats.Active == nil || stats.Active.Operation != "primary_write" || stats.Active.Timeframe == "" || stats.Active.StartedAtMS <= 0 {
		t.Fatalf("expected one pending final while disk is blocked: %+v", stats)
	}

	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := writer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if stats := writer.Stats(); stats.Writes != 1 || stats.Pending != 0 {
		t.Fatalf("blocked final was not drained: %+v", stats)
	}
}

func TestAsyncWriterRejectsFormingBar(t *testing.T) {
	store := New(t.TempDir())
	writer := NewAsyncWriter(store, 4)
	bar := testBar(time.Date(2026, 9, 30, 3, 45, 0, 0, time.UTC), 25101, 0)
	bar.Final = false
	if err := writer.AppendBar(bar); err == nil {
		t.Fatal("expected forming bar to be rejected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := writer.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPersistenceLagExcludesIdleTimeAndPreservesAdmissionFailure(t *testing.T) {
	writer := &AsyncWriter{}
	now := time.Now().UTC()
	writer.lastFlushAtMS.Store(now.Add(-time.Hour).UnixMilli())
	writer.lastQueuedAtMS.Store(now.UnixMilli())
	writer.activeSinceMS.Store(now.UnixMilli())
	writer.enqueued.Store(1)
	if stats := writer.Stats(); stats.FlushLagMS >= 30000 || stats.OldestPendingAgeMS >= 30000 {
		t.Fatalf("new write reported stale idle time as an outage: %+v", stats)
	}
	writer.activeSinceMS.Store(now.Add(-time.Minute).UnixMilli())
	if stats := writer.Stats(); stats.OldestPendingAgeMS < 30000 {
		t.Fatalf("stalled request age missing: %+v", stats)
	}
	writer.admissionError = "independent journal full"
	writer.recordWriteSuccess(1)
	if stats := writer.Stats(); stats.LastError != "independent journal full" {
		t.Fatalf("primary replay concealed admission failure: %+v", stats)
	}
}

func TestIndependentAdmissionQueueFullRejectsBeforeDurableAppend(t *testing.T) {
	store := New(t.TempDir())
	at := time.Now().UTC().Truncate(30 * time.Second)
	store.cache.now = func() time.Time { return at }
	inbox := &fixtureLiveInbox{}
	store.admission = inbox
	// A deliberately stalled worker with one available queue slot.
	writer := &AsyncWriter{store: store, queue: make(chan persistRequest, 1),
		closing: make(chan struct{}), writeFn: store.appendBarDisk}
	first := testBar(at, 100, 0)
	if err := writer.AppendBar(first); err != nil {
		t.Fatal(err)
	}
	next := testBar(at.Add(30*time.Second), 101, 0)
	done := make(chan error, 1)
	go func() { done <- writer.AppendBar(next) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("full independent queue acknowledged a new bar")
		}
	case <-time.After(time.Second):
		// Unblock a regressed implementation before ending the test.
		<-writer.queue
		<-done
		t.Fatal("independent admission waited on stalled primary queue")
	}
	if inbox.Pending() != 1 || writer.Stats().Enqueued != 1 || writer.Stats().LastError == "" || writer.Stats().AdmissionRejected != 1 {
		t.Fatalf("unadmitted bar entered durable queue: %+v", writer.Stats())
	}
	<-writer.queue
	if err := writer.AppendBar(next); err != nil {
		t.Fatal("queue did not resume after capacity became available", err)
	}
	if inbox.Pending() != 2 || writer.Stats().LastError != "" || writer.Stats().AdmissionRejected != 1 {
		t.Fatal("successful retry did not restore admission")
	}
}

func TestPersistenceStagesIdentifyBlockedStripeAndCompletedSync(t *testing.T) {
	store := New(t.TempDir())
	at := time.Now().UTC().Truncate(30 * time.Second)
	bar := testBar(at, 100, 0)
	lock := store.diskLock(store.dayPath(bar.InstrumentID, bar.Timeframe, bar.OpenTime))
	lock.Lock()
	done := make(chan error, 1)
	go func() { done <- store.AppendBar(bar) }()
	deadline := time.Now().Add(2 * time.Second)
	for store.persistStages.snapshot()["stripe_lock"].Active == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	blocked := store.persistStages.snapshot()
	lock.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if blocked["stripe_lock"].Active != 1 || blocked["file_sync"].Count != 0 {
		t.Fatalf("blocked lock was not distinguished from sync: %+v", blocked)
	}
	stats := store.persistStages.snapshot()
	for _, stage := range []string{"stripe_lock", "dependency_check", "file_lock", "write", "file_sync"} {
		if stats[stage].Count != 1 || stats[stage].Active != 0 {
			t.Fatalf("incomplete stage %s: %+v", stage, stats[stage])
		}
	}
}
