package history

import (
	"os"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// Only chart range reads of ordinary closed days use this optional cache.
// Direct audit/repair reads and retired-reference reconstruction are unchanged.
// The resident record count, entry count and concurrent builds are bounded.
const (
	closedRangeMaxBars    = 32768
	closedRangeMaxEntries = 8
	closedRangeTTL        = time.Minute
)

type closedRangeEntry struct {
	identity derivedSourceIdentity
	bars     []domain.Bar
	at       time.Time
}

type closedRangeCache struct {
	mu      sync.Mutex
	build   sync.Mutex
	entries map[string]closedRangeEntry
	count   int
}

func ordinaryClosedIdentity(path string) (derivedSourceIdentity, bool) {
	if _, err := os.Lstat(path + ".ref"); !os.IsNotExist(err) {
		return derivedSourceIdentity{}, false
	}
	return derivedSourceFiles(path)
}

func (s *Store) closedRangeDay(id, tf string, day time.Time) ([]domain.Bar, bool) {
	if s.root == "" || id == "" || s.cache == nil ||
		!day.Before(s.cache.now().UTC().Truncate(24*time.Hour)) {
		return nil, false
	}
	switch tf {
	case "5s", "15s", "30s", "1m":
	default:
		return nil, false
	}
	path := s.dayPath(id, tf, day)
	key := cacheSeriesKey(id, tf) + "\x00" + day.Format("2006-01-02")
	c := &s.closed
	identity, ok := ordinaryClosedIdentity(path)
	if !ok {
		c.mu.Lock()
		c.remove(key)
		c.mu.Unlock()
		return nil, false
	}
	if bars, ok := c.lookup(key, identity); ok {
		return bars, true
	}
	// Never queue unrelated range requests behind an expensive cache build.
	// Contended misses use the existing window reader with its usual limits.
	if !c.build.TryLock() {
		return nil, false
	}
	defer c.build.Unlock()
	if bars, ok := c.lookup(key, identity); ok {
		return bars, true
	}
	bars, err := s.loadDayDisk(id, tf, day)
	after, stable := ordinaryClosedIdentity(path)
	if err != nil || !stable || !identity.equal(after) ||
		len(bars) == 0 || len(bars) > closedRangeMaxBars {
		return nil, false
	}
	// These records are immutable. LoadRange copies its selected window.
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remove(key)
	if c.entries == nil {
		c.entries = make(map[string]closedRangeEntry)
	}
	for len(c.entries) >= closedRangeMaxEntries || c.count+len(bars) > closedRangeMaxBars {
		var oldest string
		var at time.Time
		for k, entry := range c.entries {
			if at.IsZero() || entry.at.Before(at) {
				oldest, at = k, entry.at
			}
		}
		c.remove(oldest)
	}
	c.entries[key] = closedRangeEntry{identity: after, bars: bars, at: time.Now()}
	c.count += len(bars)
	return bars, true
}

func (c *closedRangeCache) lookup(key string, identity derivedSourceIdentity) ([]domain.Bar, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if !identity.equal(entry.identity) || time.Since(entry.at) >= closedRangeTTL {
		c.remove(key)
		return nil, false
	}
	return entry.bars, true
}

// Caller owns mu.
func (c *closedRangeCache) remove(key string) {
	if entry, ok := c.entries[key]; ok {
		c.count -= len(entry.bars)
		delete(c.entries, key)
	}
}
