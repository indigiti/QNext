package history

import (
	"io"
	"os"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// Only chart range reads of closed days use this optional cache.
// Verified live dependencies are eligible; independent retired archives and
// direct audit/repair reads always retain their uncached validation path.
// The resident record count, entry count and concurrent builds are bounded.
const (
	closedRangeMaxBars    = 32768
	closedRangeMaxEntries = 8
	closedRangeTTL        = time.Minute
)

type closedRangeEntry struct {
	identity closedRangeIdentity
	bars     []domain.Bar
	at       time.Time
}

type closedRangeCache struct {
	mu      sync.Mutex
	build   sync.Mutex
	entries map[string]closedRangeEntry
	count   int
}

// The persistent 1s index only accepts ordinary physical partitions.
// Keep this contract separate from the dependency-aware range identity.
func ordinaryClosedIdentity(path string) (derivedSourceIdentity, bool) {
	if _, err := os.Lstat(path + ".ref"); !os.IsNotExist(err) {
		return derivedSourceIdentity{}, false
	}
	return derivedSourceFiles(path)
}

type closedRangeIdentity struct {
	target derivedSourceIdentity
	source derivedSourceIdentity
	ref    os.FileInfo
}

func (i closedRangeIdentity) equal(other closedRangeIdentity) bool {
	return i.target.equal(other.target) && i.source.equal(other.source) && sameDerivedFile(i.ref, other.ref)
}

// Every file participating in a verified live reference is part of the
// cache identity, including a later physical target correction overlay.
func (s *Store) closedDayIdentity(id, tf string, day time.Time) (closedRangeIdentity, bool) {
	path := s.dayPath(id, tf, day)
	ref, err := os.Lstat(path + ".ref")
	if os.IsNotExist(err) {
		switch tf {
		case "5s", "15s", "30s", "1m":
			target, ok := derivedSourceFiles(path)
			return closedRangeIdentity{target: target}, ok
		default:
			return closedRangeIdentity{}, false
		}
	}
	sourceTF, supported := liveDependencySource(tf)
	if err != nil || !supported || !ref.Mode().IsRegular() || ref.Size() <= 0 || ref.Size() > maxLiveDependencyBytes {
		return closedRangeIdentity{}, false
	}
	source, ok := derivedSourceFiles(s.dayPath(id, sourceTF, day))
	if !ok {
		return closedRangeIdentity{}, false
	}
	identity := closedRangeIdentity{source: source, ref: ref}
	var size int64
	for _, compressed := range []bool{false, true} {
		name := path
		if compressed {
			name += ".gz"
		}
		info, err := os.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > derivedMaxSourceBytes-size {
			return closedRangeIdentity{}, false
		}
		size += info.Size()
		if compressed {
			identity.target.compressed = info
		} else {
			identity.target.plain = info
		}
	}
	return identity, true
}

// Check the versioned header only on a miss. Never cache a retired archive
// whose external backup or independently certified digest may have changed.
func liveClosedReference(path string, expected os.FileInfo) bool {
	file, err := os.Open(path + ".ref")
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !sameDerivedFile(info, expected) {
		return false
	}
	var prefix [64]byte
	n, err := io.ReadFull(file, prefix[:])
	return (err == nil || err == io.ErrUnexpectedEOF) && isLiveDependencyReference(prefix[:n])
}

func (s *Store) closedRangeDay(id, tf string, day time.Time) ([]domain.Bar, bool) {
	if s.root == "" || id == "" || s.cache == nil ||
		!day.Before(s.cache.now().UTC().Truncate(24*time.Hour)) {
		return nil, false
	}
	path := s.dayPath(id, tf, day)
	key := cacheSeriesKey(id, tf) + "\x00" + day.Format("2006-01-02")
	c := &s.closed
	identity, ok := s.closedDayIdentity(id, tf, day)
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
	if identity.ref != nil && !liveClosedReference(path, identity.ref) {
		return nil, false
	}
	bars, err := s.loadDayDisk(id, tf, day)
	after, stable := s.closedDayIdentity(id, tf, day)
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

func (c *closedRangeCache) lookup(key string, identity closedRangeIdentity) ([]domain.Bar, bool) {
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
