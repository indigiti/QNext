package volumeledger

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

const schema = "QNEXT.FUTURES_VOLUME/1"

var pathReplacer = strings.NewReplacer(":", "_", "/", "_", "\\", "_", "..", "_")

// Entry is an independently persisted traded-volume delta. No synthetic or
// cash-index quote is authoritative for this record.
type Entry struct {
	Schema           string  `json:"schema"`
	TargetID         string  `json:"target_instrument_id"`
	SourceID         string  `json:"source_instrument_id"`
	Provider         string  `json:"provider"`
	EventTimeMS      int64   `json:"event_time_ms"`
	Quantity         float64 `json:"quantity"`
	SourcePrice      float64 `json:"source_price,omitempty"`
	CumulativeVolume float64 `json:"cumulative_volume"`
	Sequence         uint64  `json:"sequence"`
}

type Ledger struct {
	root     string
	mu       sync.Mutex
	observer func(domain.Tick, domain.Tick)
}

func New(root string) *Ledger {
	return &Ledger{root: filepath.Join(root, "futures-volume-ledger")}
}

// SetObserver installs a nonblocking passive observer, after successful writes.
func (l *Ledger) SetObserver(observer func(domain.Tick, domain.Tick)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.observer = observer
}

func validRecord(source, routed domain.Tick) bool {
	return source.InstrumentID != "" && routed.InstrumentID != "" &&
		source.InstrumentID != routed.InstrumentID &&
		!source.EventTime.IsZero() && routed.EventTime.Equal(source.EventTime) &&
		routed.Quantity > 0 && !math.IsNaN(routed.Quantity) && !math.IsInf(routed.Quantity, 0) &&
		routed.Provider == "upstox-futures-proxy"
}

// Record is deliberately on the futures-proxy path only. Append plus fsync
// completes before the delta is applied to canonical candles; an I/O failure
// fails closed instead of silently publishing unjournaled volume.
func (l *Ledger) Record(source, routed domain.Tick) error {
	if l == nil || l.root == "" {
		return errors.New("futures volume ledger is not configured")
	}
	if !validRecord(source, routed) {
		return errors.New("invalid futures-proxy volume record")
	}
	entry := Entry{
		Schema: schema, TargetID: routed.InstrumentID,
		SourceID: source.InstrumentID, Provider: source.Provider,
		EventTimeMS: source.EventTime.UTC().UnixMilli(),
		Quantity:    routed.Quantity, CumulativeVolume: source.CumulativeVolume,
		Sequence: source.Sequence,
	}
	if source.Price > 0 && !math.IsNaN(source.Price) && !math.IsInf(source.Price, 0) {
		entry.SourcePrice = source.Price
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := l.path(entry.TargetID, source.EventTime)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	n, writeErr := file.Write(data)
	syncErr := error(nil)
	if writeErr == nil && n == len(data) {
		syncErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	if err := errors.Join(syncErr, closeErr); err != nil {
		return err
	}
	if l.observer != nil {
		l.observer(source, routed)
	}
	return nil
}

// Sum distinguishes a real source observation from an unknown zero.
func (l *Ledger) Sum(targetID string, from, to time.Time) (float64, bool, error) {
	entries, err := l.Read(targetID, from, to)
	if err != nil {
		return 0, false, err
	}
	var sum float64
	for _, entry := range entries {
		sum += entry.Quantity
	}
	return sum, len(entries) > 0, nil
}

// Read returns only verified recorded deltas, scanning each day's file once.
// Deduplication keys survive process restarts and source replay.
func (l *Ledger) Read(targetID string, from, to time.Time) ([]Entry, error) {
	if l == nil || l.root == "" || targetID == "" || from.IsZero() ||
		!from.Before(to) || to.Sub(from) > 32*24*time.Hour {
		return nil, errors.New("invalid futures volume query")
	}
	from, to = from.UTC(), to.UTC()
	files, err := l.snapshotFiles(targetID, from, to)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, snapshot := range files {
			_ = snapshot.file.Close()
		}
	}()
	var result []Entry
	seen := make(map[string]bool)
	for _, snapshot := range files {
		scanner := bufio.NewScanner(io.NewSectionReader(snapshot.file, 0, snapshot.size))
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			var entry Entry
			if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
				return nil, fmt.Errorf("corrupted volume ledger: %w", err)
			}
			if entry.Schema != schema || entry.TargetID != targetID {
				return nil, errors.New("invalid volume ledger provenance")
			}
			at := time.UnixMilli(entry.EventTimeMS)
			if at.Before(from) || !at.Before(to) {
				continue
			}
			if entry.Quantity <= 0 || math.IsNaN(entry.Quantity) || math.IsInf(entry.Quantity, 0) {
				return nil, errors.New("invalid stored futures quantity")
			}
			key := fmt.Sprintf("%s|%d|%.9f|%.9f", entry.SourceID, entry.EventTimeMS, entry.CumulativeVolume, entry.Quantity)
			if seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, entry)
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

type ledgerFileSnapshot struct {
	file *os.File
	size int64
}

// Snapshot durable byte boundaries under the same lock as Record. The
// append-only file descriptors can be scanned outside it without waiting
// for unrelated historical reconciliation to finish.
func (l *Ledger) snapshotFiles(targetID string, from, to time.Time) ([]ledgerFileSnapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var files []ledgerFileSnapshot
	success := false
	defer func() {
		if !success {
			for _, snapshot := range files {
				_ = snapshot.file.Close()
			}
		}
	}()
	for day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC); day.Before(to); day = day.AddDate(0, 0, 1) {
		file, err := os.Open(l.path(targetID, day))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := file.Stat()
		if err != nil {
			_ = file.Close()
			return nil, err
		}
		if !info.Mode().IsRegular() {
			_ = file.Close()
			return nil, errors.New("volume ledger is not a regular file")
		}
		// Record always appends a newline. Even a syntactically valid JSON
		// suffix without it is not a complete journal record.
		if info.Size() > 0 {
			var last [1]byte
			if _, err := file.ReadAt(last[:], info.Size()-1); err != nil || last[0] != '\n' {
				_ = file.Close()
				return nil, errors.New("incomplete volume ledger record")
			}
		}
		files = append(files, ledgerFileSnapshot{file: file, size: info.Size()})
	}
	success = true
	return files, nil
}

func (l *Ledger) path(targetID string, at time.Time) string {
	name := pathReplacer.Replace(targetID)
	return filepath.Join(l.root, name, at.UTC().Format("2006-01-02")+".jsonl")
}
