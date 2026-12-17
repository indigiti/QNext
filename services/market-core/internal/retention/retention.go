// Package retention coordinates closed historical partitions with the
// supervisor's online recycle worker. Live-day writes bypass this lock.
package retention

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

const Protocol = "QNEXT_ONLINE_RETENTION_V1"

// PermanentMarketHistory is a startup policy. A present marker (including
// an invalid marker) fails closed against age-based candle destruction.
// Operators change it only with all writers and cleanup workers stopped.
func PermanentMarketHistory(storageRoot string) bool {
	if storageRoot == "" {
		return false
	}
	config := filepath.Join(filepath.Dir(filepath.Clean(storageRoot)), "config")
	if info, err := os.Lstat(config); err == nil && !info.IsDir() {
		return true
	} else if err != nil && !os.IsNotExist(err) {
		return true
	}
	_, err := os.Lstat(filepath.Join(config, "canonical-candles-permanent"))
	return !os.IsNotExist(err)
}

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
	case "3M":
		day = day.AddDate(0, 0, 93)
	case "6M":
		day = day.AddDate(0, 0, 185)
	case "12M":
		day = day.AddDate(0, 0, 367)
	case "1s", "5s", "10s", "15s", "30s", "45s",
		"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
		"1h", "2h", "3h", "4h":
		return day.Before(Cutoff(now))
	default:
		return false
	}
	return !day.After(Cutoff(now))
}

// Only cold partitions near or outside the retention boundary need the
// lock. Include the boundary day so a midnight rollover cannot race expiry.
func LockClosed(root string, day, now time.Time) (func(), error) {
	if root == "" || !Enabled() || !day.UTC().Before(Cutoff(now).AddDate(0, 0, 1)) {
		return func() {}, nil
	}
	return sharedLock(root)
}

// SyncPath persists a partition and its ancestor directory entries through
// the storage root. A caller must already own the relevant writer lock.
func SyncPath(root, path string) error {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	for {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		if err := errors.Join(file.Sync(), file.Close()); err != nil {
			return err
		}
		if path == root {
			return nil
		}
		parent := filepath.Dir(path)
		if parent == path {
			return errors.New("partition sync escaped storage root")
		}
		path = parent
	}
}
