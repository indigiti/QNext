package history

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestAsyncCloseDeadlineUnderSaturatedQueueAndDiskFailure(t *testing.T) {
	for _, batch := range []bool{false, true} {
		name := "single"
		if batch {
			name = "batch"
		}
		t.Run(name, func(t *testing.T) {
			store := New(t.TempDir())
			writer := newAsyncWriter(store, 1, batch)
			at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
			failed := make(chan struct{})
			recovered := make(chan struct{})
			var failOnce, recoverOnce sync.Once
			recoverDisk := func() { recoverOnce.Do(func() { close(recovered) }) }
			t.Cleanup(func() {
				recoverDisk()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := writer.Close(ctx); err != nil {
					t.Errorf("cleanup writer: %v", err)
				}
			})
			writer.writeFn = func(bar domain.Bar) error {
				select {
				case <-recovered:
					return store.appendBarDisk(bar)
				default:
					failOnce.Do(func() { close(failed) })
					return errors.New("injected persistent disk error")
				}
			}
			if err := writer.AppendBar(testBar(at, 25000, 0)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-failed:
			case <-time.After(2 * time.Second):
				t.Fatal("write failure not exercised")
			}
			if err := writer.AppendBar(testBar(at.Add(30*time.Second), 25001, 0)); err != nil {
				t.Fatal(err)
			}
			third := make(chan error, 1)
			go func() {
				third <- writer.AppendBar(testBar(at.Add(60*time.Second), 25002, 0))
			}()
			deadline := time.After(2 * time.Second)
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for writer.Stats().Enqueued != 3 {
				select {
				case <-deadline:
					t.Fatal("third final did not reach saturated submission")
				case <-ticker.C:
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
			defer cancel()
			closed := make(chan error, 1)
			go func() { closed <- writer.Close(ctx) }()
			select {
			case err := <-closed:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("shutdown must report deadline, got %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("shutdown blocked on saturated submission instead of respecting context")
			}
			rejected := make(chan error, 1)
			go func() {
				rejected <- writer.AppendBar(testBar(at.Add(90*time.Second), 25003, 0))
			}()
			select {
			case err := <-rejected:
				if err == nil {
					t.Fatal("closing writer admitted a new final")
				}
			case <-time.After(time.Second):
				t.Fatal("closing writer blocked a new producer")
			}
			if stats := writer.Stats(); stats.Pending != 3 || stats.Writes != 0 {
				t.Fatalf("accepted records lost or falsely acknowledged: %+v", stats)
			}
			recoverDisk()
			select {
			case err := <-third:
				if err != nil {
					t.Fatalf("previously accepted submission rejected: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("accepted submission did not resume")
			}
			drain, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			if err := writer.Close(drain); err != nil {
				t.Fatal(err)
			}
			if stats := writer.Stats(); stats.Pending != 0 || stats.Writes != 3 {
				t.Fatalf("recovery did not drain accepted finals: %+v", stats)
			}
			bars, err := New(store.root).LoadDay("NSE:NIFTY50", "30s", at)
			if err != nil || len(bars) != 3 {
				t.Fatalf("restart history mismatch: %+v %v", bars, err)
			}
			for i, bar := range bars {
				if bar.Close != 25000+float64(i) || !bar.Final {
					t.Fatalf("final order or values changed: %+v", bars)
				}
			}
		})
	}
}
