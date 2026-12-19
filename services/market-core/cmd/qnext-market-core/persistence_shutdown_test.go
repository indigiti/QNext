package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloseHistoryWritersWaitsForAcceptedQueueAfterTimeout(t *testing.T) {
	var calls atomic.Int32
	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	done := make(chan error, 1)
	defer func() {
		select {
		case <-releaseRetry:
		default:
			close(releaseRetry)
		}
	}()

	closeWriters := func(ctx context.Context) error {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		close(retryStarted)
		<-releaseRetry
		return nil
	}
	go func() {
		done <- closeHistoryWritersUntilDrained(20*time.Millisecond, closeWriters)
	}()

	select {
	case <-retryStarted:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not wait for a final history drain after the deadline")
	}
	select {
	case err := <-done:
		t.Fatalf("shutdown returned before accepted history became durable: %v", err)
	default:
	}

	close(releaseRetry)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("drained shutdown returned an error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not finish after the history queue drained")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected a deadline attempt and a final drain wait, got %d calls", got)
	}
}
