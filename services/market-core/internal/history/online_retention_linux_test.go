package history

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

func TestOnlineRetentionCurrentWriteBypassesColdLock(t *testing.T) {
	t.Setenv(retention.Protocol, "1")
	root := t.TempDir()
	store := New(root)
	now := time.Now().UTC()
	old := domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "1s",
		OpenTime: retention.Cutoff(now).Add(-time.Second), CloseTime: retention.Cutoff(now),
		Open: 100, High: 100, Low: 100, Close: 100, Final: true}
	if err := store.AppendBar(old); !errors.Is(err, ErrHistoryExpired) {
		t.Fatalf("expired candle accepted: %v", err)
	}
	file, err := os.OpenFile(filepath.Join(root, ".history-retention.lock"), os.O_CREATE|os.O_RDWR, 0640)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	live := old
	live.OpenTime = now.Truncate(time.Second)
	live.CloseTime = live.OpenTime.Add(time.Second)
	result := make(chan error, 1)
	go func() { result <- store.AppendBar(live) }()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cold cleanup blocked current-day recording")
	}
	if _, err := os.Stat(store.dayPath(old.InstrumentID, old.Timeframe, old.OpenTime)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired partition recreated")
	}
}
