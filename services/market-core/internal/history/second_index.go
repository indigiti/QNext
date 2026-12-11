package history

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

const (
	secondIndexSlots = 8
	secondIndexBytes = 2 * 1024 * 1024
	secondSourceMax  = 32 * 1024 * 1024
	secondIndexLimit = 32768
)

type secondOffset struct {
	Time     int64  `json:"t"`
	Offset   int    `json:"o"`
	Length   int    `json:"l"`
	Revision uint32 `json:"r"`
}

type secondIndex struct {
	Key    string         `json:"key"`
	Source string         `json:"source"`
	Rows   []secondOffset `json:"rows"`
}

type secondIndexEnvelope struct {
	Digest string          `json:"sha256"`
	Data   json.RawMessage `json:"data"`
}

// EnablePersistentSecondIndex must be called before serving requests.
// Only plain, closed-day 1s chart windows use this optional derived cache.
func (s *Store) EnablePersistentSecondIndex(enabled bool) {
	s.indexed = enabled
}

func secondDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func secondIndexRecord(line []byte, id string, day time.Time) (barRecord, bool) {
	var r barRecord
	if len(line) == 0 || len(line) > 1024*1024 || json.Unmarshal(line, &r) != nil ||
		(r.Schema != barRecordSchema && r.Schema != barRecordSchemaV1) ||
		r.InstrumentID != id || r.Timeframe != "1s" ||
		r.OpenTimeMS < day.UnixMilli() || r.OpenTimeMS >= day.AddDate(0, 0, 1).UnixMilli() {
		return r, false
	}
	return r, true
}

func makeSecondIndex(raw []byte, id string, day time.Time, key, digest string) (secondIndex, bool) {
	index := secondIndex{Key: key, Source: digest}
	latest := make(map[int64]secondOffset)
	for offset, count := 0, 0; offset < len(raw); count++ {
		if count >= 2*secondIndexLimit {
			return index, false
		}
		length := bytes.IndexByte(raw[offset:], '\n')
		if length < 0 {
			length = len(raw) - offset
		}
		r, ok := secondIndexRecord(raw[offset:offset+length], id, day)
		if !ok {
			return index, false
		}
		if prior, exists := latest[r.OpenTimeMS]; !exists || r.Revision >= prior.Revision {
			latest[r.OpenTimeMS] = secondOffset{Time: r.OpenTimeMS, Offset: offset, Length: length, Revision: r.Revision}
		}
		if len(latest) > secondIndexLimit {
			return index, false
		}
		offset += length + 1
	}
	for _, row := range latest {
		index.Rows = append(index.Rows, row)
	}
	sort.Slice(index.Rows, func(i, j int) bool { return index.Rows[i].Time < index.Rows[j].Time })
	return index, len(index.Rows) > 0
}

func readSecondIndex(path, key, digest string, size int) (secondIndex, bool) {
	var index secondIndex
	raw, err := readSmallHistoryFile(path, secondIndexBytes)
	if err != nil {
		return index, false
	}
	var env secondIndexEnvelope
	if json.Unmarshal(raw, &env) != nil || secondDigest(env.Data) != env.Digest ||
		json.Unmarshal(env.Data, &index) != nil || index.Key != key || index.Source != digest ||
		len(index.Rows) == 0 || len(index.Rows) > secondIndexLimit {
		return index, false
	}
	for i, row := range index.Rows {
		if row.Offset < 0 || row.Length <= 0 || row.Length > 1024*1024 ||
			row.Offset > size || row.Length > size-row.Offset ||
			(i > 0 && row.Time <= index.Rows[i-1].Time) {
			return index, false
		}
	}
	return index, true
}

func writeSecondIndex(path string, index secondIndex) {
	data, err := json.Marshal(index)
	if err != nil {
		return
	}
	raw, err := json.Marshal(secondIndexEnvelope{Digest: secondDigest(data), Data: data})
	if err != nil || len(raw) > secondIndexBytes {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".second-index-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	closeErr := f.Close()
	if err == nil && closeErr == nil {
		// This is disposable cache metadata, not canonical durability.
		// Atomic publication plus content checksum makes torn data a miss.
		_ = os.Rename(f.Name(), path)
	}
}

func (s *Store) indexedSecondWindow(id, tf string, day, from, to time.Time) ([]domain.Bar, bool) {
	if !s.indexed || tf != "1s" || !day.Before(s.cache.now().UTC().Truncate(24*time.Hour)) ||
		(!from.After(day) && !to.Before(day.AddDate(0, 0, 1))) || !s.indexBuild.TryLock() {
		return nil, false
	}
	defer s.indexBuild.Unlock()
	path := s.dayPath(id, tf, day)
	lock := s.diskLock(path)
	lock.Lock()
	defer lock.Unlock()
	before, ok := ordinaryClosedIdentity(path)
	if !ok || before.plain == nil || before.compressed != nil || before.plain.Size() > secondSourceMax {
		return nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	if err := lockHistoryFile(file, false); err != nil {
		return nil, false
	}
	info, err := file.Stat()
	if err != nil || !sameDerivedFile(before.plain, info) {
		return nil, false
	}
	// Hash the entire bounded source, including records outside the window.
	// Avoid re-decoding every JSON record on persistent index hits.
	raw, err := io.ReadAll(io.LimitReader(file, secondSourceMax+1))
	after, stable := ordinaryClosedIdentity(path)
	if err != nil || len(raw) > secondSourceMax || !stable || !before.equal(after) {
		return nil, false
	}
	key := cacheSeriesKey(id, tf) + "\x00" + day.Format("2006-01-02")
	digest := secondDigest(raw)
	dir := filepath.Join(s.root, "history-index")
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return nil, false
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	slot := sha256.Sum256([]byte(key))
	indexPath := filepath.Join(dir, fmt.Sprintf("second-v1-%d.json", int(slot[0])%secondIndexSlots))
	index, hit := readSecondIndex(indexPath, key, digest, len(raw))
	if !hit {
		index, ok = makeSecondIndex(raw, id, day, key, digest)
		if !ok {
			return nil, false
		}
		writeSecondIndex(indexPath, index)
	}
	start := sort.Search(len(index.Rows), func(i int) bool { return !time.UnixMilli(index.Rows[i].Time).Before(from) })
	end := sort.Search(len(index.Rows), func(i int) bool { return !time.UnixMilli(index.Rows[i].Time).Before(to) })
	bars := make([]domain.Bar, 0, end-start)
	for _, row := range index.Rows[start:end] {
		r, valid := secondIndexRecord(raw[row.Offset:row.Offset+row.Length], id, day)
		if !valid || r.OpenTimeMS != row.Time || r.Revision != row.Revision {
			return nil, false
		}
		bars = append(bars, r.toBar())
	}
	return bars, true
}
