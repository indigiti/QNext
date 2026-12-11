package history

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestRollingExpiryBoundaryAndWriteGuard(t *testing.T) {
	private := t.TempDir()
	root := filepath.Join(private, "storage")
	config := filepath.Join(private, "config")
	if err := os.MkdirAll(config, 0750); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	cutoff := now.Truncate(24 * time.Hour).AddDate(0, 0, -29)
	old := domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "1s",
		OpenTime: cutoff.Add(-time.Second), CloseTime: cutoff,
		Open: 100, High: 100, Low: 100, Close: 100, Final: true}
	if !expiredIntradayBar(old, now) {
		t.Fatal("expired partition accepted")
	}
	recent := old
	recent.OpenTime = cutoff
	recent.CloseTime = cutoff.Add(time.Second)
	if expiredIntradayBar(recent, now) {
		t.Fatal("inclusive retention boundary rejected")
	}
	if err := New(root).AppendBar(old); err != nil {
		t.Fatal("unconfigured expiry must not change existing behavior", err)
	}
	if err := os.WriteFile(filepath.Join(config, "candle-expiry-30d-enabled"), []byte(rollingExpiryConfirmation), 0640); err != nil {
		t.Fatal(err)
	}
	store := New(root)
	if err := store.AppendBar(old); !errors.Is(err, ErrHistoryExpired) {
		t.Fatalf("expired write not rejected: %v", err)
	}
	if err := store.appendSameFileBatch([]domain.Bar{old}); !errors.Is(err, ErrHistoryExpired) {
		t.Fatalf("expired batch not rejected: %v", err)
	}
	if err := store.AppendBar(recent); err != nil {
		t.Fatal(err)
	}
	// Old data remains readable until the authorized offline worker expires
	// it; pinned historical days are read-only, not silently overwritten.
	bars, err := store.LoadDay(old.InstrumentID, old.Timeframe, old.OpenTime)
	if err != nil || len(bars) != 1 {
		t.Fatalf("expiry guard changed existing read: %v %d", err, len(bars))
	}
	calendar := old
	calendar.Timeframe = "1M"
	if expiredIntradayBar(calendar, now) {
		t.Fatal("calendar buckets cannot expire by open day alone")
	}
}
