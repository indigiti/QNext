package research

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// MaxSynPlusReplayObservations bounds both legacy sampled and compact tick journals.
const MaxSynPlusReplayObservations = 1000000
const MaxSynPlusReplayBytes = 512 * 1024 * 1024

// ReadSynPlusDay reads a bounded, immutable prefix of the current UTC day's
// durable research journal before the live collector begins writing. A
// duplicate observation must agree with the original; conflicting or
// out-of-order observations fail closed rather than fabricate OHLC.
func ReadSynPlusDay(root, instrumentID string, through time.Time) ([]SynPlusSnapshot, error) {
	var snapshots []SynPlusSnapshot
	_, err := ReplaySynPlusDay(root, instrumentID, through, func(snapshot SynPlusSnapshot) error {
		snapshots = append(snapshots, snapshot)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snapshots, nil
}

// ReplaySynPlusDay validates the same immutable journal prefix without
// retaining every snapshot. The visitor must modify only private candidate
// state; no writes or publication until this function returns successfully.
func ReplaySynPlusDay(root, instrumentID string, through time.Time, visit func(SynPlusSnapshot) error) (int, error) {
	cursor, err := ReplaySynPlusDayFrom(root, instrumentID, through, nil, visit)
	return cursor.Count, err
}

// SynPlusReplayCursor binds an exact validated prefix to a private recovery
// state. A checkpoint may resume only at a complete line boundary and only
// if every observation in that prefix was within its cutoff.
type SynPlusReplayCursor struct {
	Bytes    int64
	Digest   string
	Count    int
	Last     SynPlusSnapshot
	Through  time.Time
	Complete bool
}

func ReplaySynPlusDayFrom(root, instrumentID string, through time.Time, prior *SynPlusReplayCursor, visit func(SynPlusSnapshot) error) (SynPlusReplayCursor, error) {
	if visit == nil {
		return SynPlusReplayCursor{}, errors.New("SYN+ recovery visitor is required")
	}
	if root == "" || instrumentID == "" || through.IsZero() {
		return SynPlusReplayCursor{}, errors.New("SYN+ recovery requires storage, instrument and cutoff")
	}
	day := through.UTC().Truncate(24 * time.Hour)
	unlock, err := retention.LockClosed(root, day, time.Now())
	if err != nil {
		return SynPlusReplayCursor{}, err
	}
	defer unlock()
	path := filepath.Join(root, "research", "synthetic", "1s", day.Format("2006"), day.Format("01"), day.Format("2006-01-02")+".jsonl")
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && prior == nil {
		return SynPlusReplayCursor{}, nil
	}
	if err != nil {
		return SynPlusReplayCursor{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return SynPlusReplayCursor{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxSynPlusReplayBytes {
		return SynPlusReplayCursor{}, errors.New("SYN+ recovery journal exceeds bounded day size")
	}
	// Even a syntactically valid final JSON object is not a complete
	// journal record without its delimiter. Reject before visiting data.
	if err := checkResearchTail(file, info); err != nil {
		return SynPlusReplayCursor{}, err
	}
	hash := sha256.New()
	var offset int64
	count := 0
	var last SynPlusSnapshot
	var futureSeen bool
	if prior != nil {
		if !prior.Complete || prior.Bytes <= 0 || prior.Bytes > info.Size() || prior.Count < 0 ||
			prior.Count > MaxSynPlusReplayObservations || prior.Through.After(through) || !prior.Through.UTC().Truncate(24*time.Hour).Equal(day) {
			return SynPlusReplayCursor{}, errors.New("invalid SYN+ checkpoint cursor")
		}
		var tail [1]byte
		if _, err := file.ReadAt(tail[:], prior.Bytes-1); err != nil || tail[0] != '\n' {
			return SynPlusReplayCursor{}, errors.New("SYN+ checkpoint not on record boundary")
		}
		if _, err := io.Copy(hash, io.NewSectionReader(file, 0, prior.Bytes)); err != nil {
			return SynPlusReplayCursor{}, err
		}
		if hex.EncodeToString(hash.Sum(nil)) != prior.Digest {
			return SynPlusReplayCursor{}, errors.New("SYN+ checkpoint source prefix changed")
		}
		offset, count, last = prior.Bytes, prior.Count, prior.Last
	}
	scanner := bufio.NewScanner(io.TeeReader(io.NewSectionReader(file, offset, info.Size()-offset), hash))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	complete := info.Size() > 0
	for scanner.Scan() {
		var snapshot SynPlusSnapshot
		if err := json.Unmarshal(scanner.Bytes(), &snapshot); err != nil {
			return SynPlusReplayCursor{}, fmt.Errorf("decode SYN+ recovery journal: %w", err)
		}
		if snapshot.Schema != SynPlusSnapshotSchema {
			return SynPlusReplayCursor{}, errors.New("unsupported SYN+ journal schema")
		}
		if snapshot.InstrumentID != instrumentID {
			continue
		}
		at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
		if at.Before(day) || !at.Before(day.Add(24*time.Hour)) {
			return SynPlusReplayCursor{}, errors.New("SYN+ snapshot outside journal day")
		}
		if at.After(through) {
			complete = false
			futureSeen = true
			continue
		}
		if futureSeen {
			return SynPlusReplayCursor{}, errors.New("out-of-order SYN+ recovery snapshot after cutoff")
		}
		if snapshot.SnapshotAtMS < last.SnapshotAtMS {
			return SynPlusReplayCursor{}, errors.New("out-of-order SYN+ recovery snapshot")
		}
		if snapshot.SnapshotAtMS == last.SnapshotAtMS {
			if reflect.DeepEqual(last, snapshot) {
				continue
			}
			if snapshot.TickOrdinal == 0 || last.TickOrdinal == 0 || snapshot.TickOrdinal <= last.TickOrdinal {
				return SynPlusReplayCursor{}, errors.New("conflicting duplicate SYN+ recovery snapshot")
			}
		}
		last = snapshot
		if snapshot.Quality != "GOOD" || snapshot.Value <= 0 {
			continue
		}
		if math.IsNaN(snapshot.Value) || math.IsInf(snapshot.Value, 0) {
			return SynPlusReplayCursor{}, errors.New("invalid SYN+ recovery price")
		}
		if count >= MaxSynPlusReplayObservations {
			return SynPlusReplayCursor{}, errors.New("SYN+ recovery exceeds bounded daily price observations")
		}
		// Only price authority and source identity are needed by the chart.
		snapshot.Candidates = nil
		if err := visit(snapshot); err != nil {
			return SynPlusReplayCursor{}, err
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		return SynPlusReplayCursor{}, err
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return SynPlusReplayCursor{}, errors.New("SYN+ recovery journal changed during replay")
	}
	return SynPlusReplayCursor{Bytes: info.Size(), Digest: hex.EncodeToString(hash.Sum(nil)),
		Count: count, Last: last, Through: through.UTC(), Complete: complete}, nil
}
