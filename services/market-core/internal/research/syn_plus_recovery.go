package research

import (
	"bufio"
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
	if visit == nil {
		return 0, errors.New("SYN+ recovery visitor is required")
	}
	if root == "" || instrumentID == "" || through.IsZero() {
		return 0, errors.New("SYN+ recovery requires storage, instrument and cutoff")
	}
	day := through.UTC().Truncate(24 * time.Hour)
	unlock, err := retention.LockClosed(root, day, time.Now())
	if err != nil {
		return 0, err
	}
	defer unlock()
	path := filepath.Join(root, "research", "synthetic", "1s", day.Format("2006"), day.Format("01"), day.Format("2006-01-02")+".jsonl")
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > 512*1024*1024 {
		return 0, errors.New("SYN+ recovery journal exceeds bounded day size")
	}
	scanner := bufio.NewScanner(io.NewSectionReader(file, 0, info.Size()))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	count := 0
	var last SynPlusSnapshot
	for scanner.Scan() {
		var snapshot SynPlusSnapshot
		if err := json.Unmarshal(scanner.Bytes(), &snapshot); err != nil {
			return 0, fmt.Errorf("decode SYN+ recovery journal: %w", err)
		}
		if snapshot.Schema != SynPlusSnapshotSchema {
			return 0, errors.New("unsupported SYN+ journal schema")
		}
		if snapshot.InstrumentID != instrumentID {
			continue
		}
		at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
		if at.Before(day) || !at.Before(day.Add(24*time.Hour)) {
			return 0, errors.New("SYN+ snapshot outside journal day")
		}
		if at.After(through) {
			continue
		}
		if snapshot.SnapshotAtMS < last.SnapshotAtMS {
			return 0, errors.New("out-of-order SYN+ recovery snapshot")
		}
		if snapshot.SnapshotAtMS == last.SnapshotAtMS {
			if !reflect.DeepEqual(last, snapshot) {
				return 0, errors.New("conflicting duplicate SYN+ recovery snapshot")
			}
			continue
		}
		last = snapshot
		if snapshot.Quality != "GOOD" || snapshot.Value <= 0 {
			continue
		}
		if math.IsNaN(snapshot.Value) || math.IsInf(snapshot.Value, 0) {
			return 0, errors.New("invalid SYN+ recovery price")
		}
		if count >= 86400 {
			return 0, errors.New("SYN+ recovery exceeds one day of sampled prices")
		}
		// Only price authority and source identity are needed by the chart.
		snapshot.Candidates = nil
		if err := visit(snapshot); err != nil {
			return 0, err
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	return count, nil
}
