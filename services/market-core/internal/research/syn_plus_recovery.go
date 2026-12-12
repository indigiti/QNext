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
	if root == "" || instrumentID == "" || through.IsZero() {
		return nil, errors.New("SYN+ recovery requires storage, instrument and cutoff")
	}
	day := through.UTC().Truncate(24 * time.Hour)
	unlock, err := retention.LockClosed(root, day, time.Now())
	if err != nil {
		return nil, err
	}
	defer unlock()
	path := filepath.Join(root, "research", "synthetic", "1s", day.Format("2006"), day.Format("01"), day.Format("2006-01-02")+".jsonl")
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 512*1024*1024 {
		return nil, errors.New("SYN+ recovery journal exceeds bounded day size")
	}
	scanner := bufio.NewScanner(io.NewSectionReader(file, 0, info.Size()))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var snapshots []SynPlusSnapshot
	var last SynPlusSnapshot
	for scanner.Scan() {
		var snapshot SynPlusSnapshot
		if err := json.Unmarshal(scanner.Bytes(), &snapshot); err != nil {
			return nil, fmt.Errorf("decode SYN+ recovery journal: %w", err)
		}
		if snapshot.Schema != SynPlusSnapshotSchema {
			return nil, errors.New("unsupported SYN+ journal schema")
		}
		if snapshot.InstrumentID != instrumentID {
			continue
		}
		at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
		if at.Before(day) || !at.Before(day.Add(24*time.Hour)) {
			return nil, errors.New("SYN+ snapshot outside journal day")
		}
		if at.After(through) {
			continue
		}
		if snapshot.SnapshotAtMS < last.SnapshotAtMS {
			return nil, errors.New("out-of-order SYN+ recovery snapshot")
		}
		if snapshot.SnapshotAtMS == last.SnapshotAtMS {
			if !reflect.DeepEqual(last, snapshot) {
				return nil, errors.New("conflicting duplicate SYN+ recovery snapshot")
			}
			continue
		}
		last = snapshot
		if snapshot.Quality != "GOOD" || snapshot.Value <= 0 {
			continue
		}
		if math.IsNaN(snapshot.Value) || math.IsInf(snapshot.Value, 0) {
			return nil, errors.New("invalid SYN+ recovery price")
		}
		if len(snapshots) >= 86400 {
			return nil, errors.New("SYN+ recovery exceeds one day of sampled prices")
		}
		// Only price authority and source identity are needed by the chart.
		snapshot.Candidates = nil
		snapshots = append(snapshots, snapshot)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return snapshots, nil
}
