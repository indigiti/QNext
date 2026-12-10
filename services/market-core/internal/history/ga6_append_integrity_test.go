package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

func TestHistoryPartialAppendRollbackPreservesFinals(t *testing.T) {
	store := New(t.TempDir())
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	first := testBar(at, 25101, 0)
	second := testBar(at.Add(30*time.Second), 25102, 0)
	if err := store.AppendBar(first); err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(first.InstrumentID, first.Timeframe, at)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(fromBar(second))
	if err != nil {
		t.Fatal(err)
	}
	data := append(record, '\n')
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("injected disk full after partial write")
	err = appendHistoryRecords(file, data, func(p []byte) (int, error) {
		n, writeErr := file.Write(p[:len(p)/2])
		if writeErr != nil {
			return n, writeErr
		}
		return n, fault
	})
	_ = file.Close()
	if !errors.Is(err, fault) {
		t.Fatalf("write error was not propagated: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("partial append changed the valid prefix: %v", err)
	}
	if err := store.AppendBar(second); err != nil {
		t.Fatal(err)
	}
	bars, err := New(store.root).LoadDay(first.InstrumentID, first.Timeframe, at)
	if err != nil || len(bars) != 2 || bars[0].Close != first.Close || bars[1].Close != second.Close {
		t.Fatalf("restart parity after retry: %+v %v", bars, err)
	}
}

func TestHistoryAbruptExitFixtureChild(t *testing.T) {
	path := os.Getenv("QNEXT_TEST_HISTORY_CRASH_PATH")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o640)
	if err != nil {
		os.Exit(21)
	}
	if err := lockHistoryFile(file, true); err != nil {
		os.Exit(22)
	}
	if _, err := file.Write([]byte("{\"schema\":\"QNEXT.HISTORY.BAR/2\"")); err != nil {
		os.Exit(22)
	}
	if err := file.Sync(); err != nil {
		os.Exit(22)
	}
	// Deliberately skip deferred close and normal process shutdown.
	os.Exit(23)
}

func TestHistoryAbruptExitRejectsTornTailWithoutModification(t *testing.T) {
	store := New(t.TempDir())
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	first := testBar(at, 25101, 0)
	if err := store.AppendBar(first); err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(first.InstrumentID, first.Timeframe, at)
	prefix, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHistoryAbruptExitFixtureChild$")
	cmd.Env = append(os.Environ(), "QNEXT_TEST_HISTORY_CRASH_PATH="+path)
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("abrupt exit fixture did not execute: %v", err)
	}
	torn, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(torn, prefix) || len(torn) <= len(prefix) {
		t.Fatalf("fixture did not preserve prefix and create torn tail: %v", err)
	}
	err = New(store.root).AppendBar(testBar(at.Add(30*time.Second), 25102, 0))
	if !errors.Is(err, ErrIncompleteHistoryTail) {
		t.Fatalf("restart must reject torn tail, got %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(torn, after) {
		t.Fatalf("restart modified damaged evidence: %v", err)
	}
	if _, err := New(store.root).LoadDay(first.InstrumentID, first.Timeframe, at); err == nil {
		t.Fatal("corrupt history must not be reported as healthy")
	}
}

func TestHistorySeparateStoreInstancesSerializeAppendAndRead(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	stores := []*Store{New(root), New(root)}
	const count = 24
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			if err := stores[i%2].AppendBar(testBar(at.Add(time.Duration(i)*30*time.Second), 25101, 0)); err != nil {
				t.Errorf("cross-store append: %v", err)
			}
		}(i)
		go func(i int) {
			defer wg.Done()
			if _, err := stores[(i+1)%2].loadDayDisk("NSE:NIFTY50", "30s", at); err != nil {
				t.Errorf("cross-store read: %v", err)
			}
		}(i)
	}
	wg.Wait()
	bars, err := New(root).LoadDay("NSE:NIFTY50", "30s", at)
	if err != nil || len(bars) != count {
		t.Fatalf("cross-store durable finals: len=%d %v", len(bars), err)
	}
}
