// Package retention coordinates closed historical partitions with the
// supervisor's online recycle worker. Live-day writes bypass this lock.
package retention

import (
	"os"
	"time"
)

const Protocol = "QNEXT_ONLINE_RETENTION_V1"

func Enabled() bool {
	return os.Getenv(Protocol) == "1"
}

func Cutoff(now time.Time) time.Time {
	return now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
}

// FullyExpired uses conservative calendar coverage, identical to the worker.
func FullyExpired(frame string, at, now time.Time) bool {
	day := at.UTC().Truncate(24 * time.Hour)
	switch frame {
	case "1D":
		day = day.AddDate(0, 0, 2)
	case "1W":
		day = day.AddDate(0, 0, 8)
	case "1M":
		day = day.AddDate(0, 0, 32)
	case "1s", "5s", "10s", "15s", "30s", "45s",
		"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
		"1h", "2h", "3h", "4h":
		return day.Before(Cutoff(now))
	default:
		return false
	}
	return !day.After(Cutoff(now))
}

// Closed partitions are the only ones the maintenance worker may remove.
// Include yesterday in the unlocked hot window; it is never an expiry target.
func LockClosed(root string, day, now time.Time) (func(), error) {
	if root == "" || !Enabled() || !day.UTC().Before(now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)) {
		return func() {}, nil
	}
	return sharedLock(root)
}
