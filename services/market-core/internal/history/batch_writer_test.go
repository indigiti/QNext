package history

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestBatchWriterRetainsRevisionsAndRetriesBeforeAcknowledgement(t *testing.T) {
	store := New(t.TempDir())
	at := time.Date(2026, 12, 7, 3, 45, 0, 0, time.UTC)
	writer := NewBatchAsyncWriter(store, 64)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	writer.writeFn = func(bar domain.Bar) error {
		once.Do(func() { close(started) })
		<-release
		return store.appendBarDisk(bar)
	}
	var attempts, largest int
	writer.batchFn = func(bars []domain.Bar) error {
		attempts++
		if len(bars) > largest {
			largest = len(bars)
		}
		if attempts == 1 {
			return errors.New("injected batch failure before append")
		}
		return store.appendSameFileBatch(bars)
	}
	if err := writer.AppendBar(testBar(at, 25000, 0)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("writer did not start")
	}
	for i := 1; i <= 16; i++ {
		if err := writer.AppendBar(testBar(at.Add(30*time.Second), 25000+float64(i), uint32(i))); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := writer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if largest != 16 || attempts != 2 {
		t.Fatalf("batch behavior largest=%d attempts=%d", largest, attempts)
	}
	if stats := writer.Stats(); stats.Pending != 0 || stats.Writes != 17 || stats.Errors != 1 || stats.DurableBatches != 1 || stats.BatchedRecords != 16 {
		t.Fatalf("incorrect durable acknowledgements: %+v", stats)
	}
	bars, err := New(store.root).LoadDay("NSE:NIFTY50", "30s", at)
	if err != nil || len(bars) != 2 || bars[1].Revision != 16 || bars[1].Close != 25016 {
		t.Fatalf("restart revision parity failed: %+v %v", bars, err)
	}
}

func TestHistoryBatchRejectsMixedFilesBeforeWriting(t *testing.T) {
	store := New(t.TempDir())
	at := time.Date(2026, 12, 7, 3, 45, 0, 0, time.UTC)
	first := testBar(at, 25000, 0)
	second := first
	second.InstrumentID = "OTHER"
	if err := store.appendSameFileBatch([]domain.Bar{first, second}); err == nil {
		t.Fatal("mixed paths accepted")
	}
	bars, err := store.LoadDay(first.InstrumentID, first.Timeframe, at)
	if err != nil || len(bars) != 0 {
		t.Fatalf("invalid batch mutated history: %+v %v", bars, err)
	}
}

func TestRecoveryBatchDurabilityAndBounds(t *testing.T) {
	store := New(t.TempDir())
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(time.Hour)
	first := testBar(at, 25101, 0)
	invalid := first
	invalid.Final = false
	if err := store.AppendRecoveryBatch([]domain.Bar{first, invalid}); err == nil {
		t.Fatal("invalid batch accepted")
	}
	if bars, err := store.LoadDay(first.InstrumentID, first.Timeframe, at); err != nil || len(bars) != 0 {
		t.Fatalf("invalid batch changed history: %+v %v", bars, err)
	}
	if err := store.AppendRecoveryBatch(make([]domain.Bar, MaxRecoveryBatch+1)); err == nil {
		t.Fatal("unbounded batch accepted")
	}
	second := testBar(at.Add(30*time.Second), 25103, 0)
	corrected := testBar(at, 25102, 1)
	if err := store.AppendRecoveryBatch([]domain.Bar{first, second, corrected}); err != nil {
		t.Fatal(err)
	}
	for _, reader := range []*Store{store, New(store.root)} {
		bars, err := reader.LoadDay(first.InstrumentID, first.Timeframe, at)
		if err != nil || len(bars) != 2 || bars[0].Revision != 1 || bars[0].Close != 25102 || bars[1].Close != 25103 {
			t.Fatalf("recovery batch revision parity: %+v %v", bars, err)
		}
	}
}
