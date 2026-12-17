package history

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// Expiry is enabled only on hosts where every historical writer, recovery
// reader and rollback path has been certified. The retirement worker uses
// the same marker; deployment never creates it automatically.
const rollingExpiryConfirmation = "30 DAY INTRADAY EXPIRY AND ALL WRITERS VERIFIED"

var ErrHistoryExpired = errors.New("history partition is outside rolling 30-day retention")

const (
	barRecordSchemaV1 = "QNEXT.HISTORY.BAR/1"
	barRecordSchema   = "QNEXT.HISTORY.BAR/2"
)

// A fixed lock table bounds memory even when callers request many paths.
const historyLockStripes = 64

type Store struct {
	root                string
	locks               [historyLockStripes]sync.Mutex
	cache               *currentDayCache
	closed              closedRangeCache
	indexed             bool
	indexBuild          sync.Mutex
	retiredResolve      HistoricalSourceResolver
	retiredReconstruct  HistoricalReconstructor
	rollingExpiry       bool
	permanentHistory    bool
	migrationAudit      *canonicalWriteAudit
	omission            *canonicalOmission
	admission           LiveAdmission
	admissionMu         sync.Mutex
	admissionWatermarks map[string]admissionWatermark
	persistStages       persistenceStages
}

// Use the sanitized on-disk path, not the raw symbol/timeframe, so aliases
// that map to the same file are serialized. Lock scope remains per Store.
func (s *Store) diskLock(path string) *sync.Mutex {
	// FNV-1a, without allocating a hash object or a byte slice.
	hash := uint32(2166136261)
	for i := 0; i < len(path); i++ {
		hash ^= uint32(path[i])
		hash *= 16777619
	}
	return &s.locks[hash%historyLockStripes]
}

type barRecord struct {
	Schema              string         `json:"schema"`
	InstrumentID        string         `json:"instrument_id"`
	Timeframe           string         `json:"timeframe"`
	OpenTimeMS          int64          `json:"open_time_ms"`
	CloseTimeMS         int64          `json:"close_time_ms"`
	Open                float64        `json:"open"`
	High                float64        `json:"high"`
	Low                 float64        `json:"low"`
	Close               float64        `json:"close"`
	Volume              float64        `json:"volume"`
	VolumeSource        string         `json:"volume_source,omitempty"`
	VolumeStatus        string         `json:"volume_status,omitempty"`
	Final               bool           `json:"final"`
	Revision            uint32         `json:"revision"`
	AuthorityProvider   string         `json:"authority_provider"`
	Quality             domain.Quality `json:"quality"`
	Recovered           bool           `json:"recovered"`
	Corrected           bool           `json:"corrected"`
	CarryForward        bool           `json:"carry_forward,omitempty"`
	CandleEngineVersion string         `json:"candle_engine_version"`
	SyntheticVersion    string         `json:"synthetic_version,omitempty"`
	SourceExpiry        string         `json:"source_expiry,omitempty"`
	SourceSequence      uint64         `json:"source_sequence,omitempty"`
	CreatedAtMS         int64          `json:"created_at_ms,omitempty"`
	CorrectedAtMS       int64          `json:"corrected_at_ms,omitempty"`
}

func New(root string) *Store {
	store := &Store{root: root, cache: newCurrentDayCache()}
	if root != "" {
		store.permanentHistory = retention.PermanentMarketHistory(root)
		raw, err := readSmallHistoryFile(filepath.Join(filepath.Dir(filepath.Clean(root)), "config", "candle-expiry-30d-enabled"), 128)
		store.rollingExpiry = err == nil && strings.TrimSpace(string(raw)) == rollingExpiryConfirmation
	}
	return store
}

// Expired intraday partitions, including pinned read-only history, must not
// be recreated by delayed feeds, replay or repair. Calendar buckets retain
// separate semantics because an open time can precede the cutoff while the
// bucket still overlaps retained history.
func expiredIntradayBar(bar domain.Bar, now time.Time) bool {
	switch bar.Timeframe {
	case "1s", "5s", "10s", "15s", "30s", "45s",
		"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
		"1h", "2h", "3h", "4h":
		cutoff := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
		return bar.OpenTime.UTC().Before(cutoff)
	default:
		return false
	}
}

// Keep synchronous, asynchronous and recovery expiry decisions identical.
func (s *Store) writeExpired(bar domain.Bar, now time.Time) bool {
	return !s.permanentHistory && ((s.rollingExpiry && expiredIntradayBar(bar, now)) ||
		(retention.Enabled() && retention.FullyExpired(bar.Timeframe, bar.OpenTime, now)))
}

func validateBar(bar domain.Bar) error {
	if bar.InstrumentID == "" || bar.Timeframe == "" || bar.OpenTime.IsZero() {
		return errors.New("bar requires instrument, timeframe, and open time")
	}
	if !bar.Final {
		return errors.New("only finalized bars may be persisted to canonical history")
	}
	return nil
}

func (s *Store) AppendBar(bar domain.Bar) error {
	if s.admission != nil {
		s.admissionMu.Lock()
		defer s.admissionMu.Unlock()
		if err := s.admission.VerifyCanonical(); err != nil {
			return err
		}
	}
	if s.root == "" {
		return errors.New("history root is required")
	}
	if err := validateBar(bar); err != nil {
		return err
	}
	if err := s.appendBarDisk(bar); err != nil {
		return err
	}
	s.observeAcceptedBar(bar)
	return nil
}

// MaxRecoveryBatch bounds the temporary encoded write buffer during REST repair.
const MaxRecoveryBatch = 256

// AppendRecoveryBatch acknowledges only durable same-file records. Validate the
// entire bounded batch before writing; retain the existing retention and lock
// checks and update the current-day cache only after a successful fsync.
func (s *Store) AppendRecoveryBatch(bars []domain.Bar) error {
	if s.admission != nil {
		s.admissionMu.Lock()
		defer s.admissionMu.Unlock()
		if err := s.admission.VerifyCanonical(); err != nil {
			return err
		}
	}
	if len(bars) > MaxRecoveryBatch {
		return errors.New("history recovery batch exceeds bound")
	}
	if err := s.appendSameFileBatch(bars); err != nil {
		return err
	}
	for _, bar := range bars {
		s.observeAcceptedBar(bar)
	}
	return nil
}

func (s *Store) appendBarDisk(bar domain.Bar) error {
	return s.appendSameFileBatch([]domain.Bar{bar})
}

// appendSameFileBatch persists an ordered batch under the same file lock
// used by normal appends. Acknowledgement follows fsync, not enqueue.
func (s *Store) appendSameFileBatch(bars []domain.Bar) error {
	if len(bars) > 0 && s.omissionScoped(bars[0]) {
		return s.appendVerifiedBatch(bars)
	}
	return s.appendPhysicalBatch(bars)
}

func (s *Store) appendPhysicalBatch(bars []domain.Bar) error {
	return s.appendPhysicalBatchWithLock(bars, false)
}

// Offline callers already hold the exclusive storage maintenance lock.
func (s *Store) appendPhysicalBatchWithLock(bars []domain.Bar, offlineLocked bool) error {
	if len(bars) == 0 {
		return nil
	}
	if s.root == "" {
		return errors.New("history root is required")
	}
	path := s.dayPath(bars[0].InstrumentID, bars[0].Timeframe, bars[0].OpenTime)
	var data []byte
	var auditCounts, auditBytes [domain.StorageClassCount]uint64
	var now time.Time
	if !s.permanentHistory && (s.rollingExpiry || retention.Enabled()) {
		now = time.Now()
	}
	for _, bar := range bars {
		if err := validateBar(bar); err != nil {
			return err
		}
		if s.writeExpired(bar, now) {
			return ErrHistoryExpired
		}
		if s.dayPath(bar.InstrumentID, bar.Timeframe, bar.OpenTime) != path {
			return errors.New("history batch must target one file")
		}
		record, err := json.Marshal(fromBar(bar))
		if err != nil {
			return err
		}
		if s.migrationAudit != nil {
			class := domain.ClassifyCandleStorage(bar)
			auditCounts[class]++
			auditBytes[class] += uint64(len(record) + 1)
		}
		if data == nil {
			data = append(record, '\n')
		} else {
			data = append(data, record...)
			data = append(data, '\n')
		}
	}
	if !offlineLocked {
		start := s.persistStages[stageRetention].begin()
		unlock, err := retention.LockClosed(s.root, bars[0].OpenTime, time.Now())
		s.persistStages[stageRetention].end(start)
		if err != nil {
			return err
		}
		defer unlock()
	}
	if s.writeExpired(bars[0], time.Now()) {
		return ErrHistoryExpired
	}
	lock := s.diskLock(path)
	start := s.persistStages[stageStripe].begin()
	lock.Lock()
	s.persistStages[stageStripe].end(start)
	defer lock.Unlock()
	start = s.persistStages[stageDependency].begin()
	err := s.protectExistingDependencySourceLocked(path, bars)
	s.persistStages[stageDependency].end(start)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := appendHistoryRecords(file, data, file.Write, &s.persistStages); err != nil {
		return err
	}
	if s.migrationAudit != nil {
		s.migrationAudit.add(auditCounts, auditBytes)
	}
	return nil
}

func (s *Store) LoadDay(instrumentID, timeframe string, day time.Time) ([]domain.Bar, error) {
	unlock, err := retention.LockClosed(s.root, day.UTC().Truncate(24*time.Hour), time.Now())
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.loadDay(instrumentID, timeframe, day, true)
}

// With copyCurrent=false, the returned slice is read-only. LoadRange selects
// and copies its own window rather than cloning the complete current day.
func (s *Store) loadDay(instrumentID, timeframe string, day time.Time, copyCurrent bool, budget ...*int64) ([]domain.Bar, error) {
	if s.root == "" {
		return nil, errors.New("history root is required")
	}
	if instrumentID == "" || timeframe == "" {
		return nil, errors.New("instrument and timeframe are required")
	}
	if s.isCurrentDay(day) {
		bars, err := s.loadCurrentDay(instrumentID, timeframe, day, budget...)
		if err != nil || !copyCurrent {
			return bars, err
		}
		return append(make([]domain.Bar, 0, len(bars)), bars...), nil
	}
	return s.loadDayDisk(instrumentID, timeframe, day, budget...)
}

func (s *Store) loadDayDisk(instrumentID, timeframe string, day time.Time, budget ...*int64) ([]domain.Bar, error) {
	return s.loadDayDiskWindow(instrumentID, timeframe, day, time.Time{}, time.Time{}, budget...)
}

// A range read can avoid retaining out-of-window records, but must still
// decode every record and validate every archive. Retired history keeps its
// complete checksum/reconstruction and overlay contract.
func (s *Store) loadDayDiskWindow(instrumentID, timeframe string, day, from, to time.Time, budget ...*int64) ([]domain.Bar, error) {
	path := s.dayPath(instrumentID, timeframe, day)
	var base map[string]domain.Bar
	if len(budget) > 0 {
		// Derived chart reads may use only canonical local sources. Never
		// recursively decode a retired archive to satisfy a derived read.
		if _, err := os.Lstat(path + ".ref"); !os.IsNotExist(err) {
			return nil, errors.New("derived source has retired reference")
		}
	} else {
		var err error
		base, err = s.readRetiredDay(instrumentID, timeframe, day, path)
		if err != nil {
			return nil, err
		}
	}
	if base != nil {
		from, to = time.Time{}, time.Time{}
	}
	latest, err := s.scanDayDiskWindow(path, from, to, budget...)
	if err != nil {
		return nil, err
	}
	if base != nil {
		for key, bar := range latest {
			if previous, ok := base[key]; !ok || bar.Revision >= previous.Revision {
				base[key] = bar
			}
		}
		latest = base
	}
	if latest == nil {
		return nil, nil
	}
	// The decoded map belongs to this reader. Sorting no longer holds the
	// file lock or delays append+fsync to the same file.
	return sortedBars(latest), nil
}

func (s *Store) scanDayDisk(path string) (map[string]domain.Bar, error) {
	return s.scanDayDiskWindow(path, time.Time{}, time.Time{})
}

func (s *Store) scanDayDiskWindow(path string, from, to time.Time, budget ...*int64) (map[string]domain.Bar, error) {
	// A scan remains mutually exclusive with append+fsync to its file.
	// Unrelated files can make progress unless they share a lock stripe.
	lock := s.diskLock(path)
	lock.Lock()
	defer lock.Unlock()

	// A compressed immutable base precedes any later JSONL repair overlay.
	// Equal revision records in the overlay win, exactly as later JSONL
	// appends did before compression. Corrupt archives fail closed.
	var latest map[string]domain.Bar
	for _, compressed := range []bool{true, false} {
		name := path
		if compressed {
			name += ".gz"
		}
		file, err := os.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if latest == nil {
			latest = make(map[string]domain.Bar)
		}
		// Cooperating writers hold an exclusive lock during append/rollback.
		// Immutable gzip archives do not need a file lock.
		if !compressed {
			err = lockHistoryFile(file, false)
		}
		if err == nil {
			err = scanHistoryFileWindow(file, compressed, latest, from, to, budget...)
		}
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	return latest, nil
}

func scanHistoryFile(file io.Reader, compressed bool, latest map[string]domain.Bar) error {
	return scanHistoryFileWindow(file, compressed, latest, time.Time{}, time.Time{})
}

func scanHistoryFileWindow(file io.Reader, compressed bool, latest map[string]domain.Bar, from, to time.Time, budget ...*int64) error {
	if compressed {
		reader, err := gzip.NewReader(file)
		if err != nil {
			return fmt.Errorf("open compressed history: %w", err)
		}
		defer reader.Close()
		file = reader
	}
	var limited *io.LimitedReader
	if len(budget) > 0 {
		// One extra byte distinguishes exact-limit EOF from truncation.
		limited = &io.LimitedReader{R: file, N: *budget[0] + 1}
		file = limited
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if limited != nil && limited.N == 0 {
			return errors.New("decoded derived source exceeds byte limit")
		}
		var record barRecord
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return fmt.Errorf("decode history record: %w", err)
		}
		if record.Schema != barRecordSchema && record.Schema != barRecordSchemaV1 {
			return fmt.Errorf("unsupported history schema %q", record.Schema)
		}
		bar := record.toBar()
		if (!from.IsZero() && bar.OpenTime.Before(from)) || (!to.IsZero() && !bar.OpenTime.Before(to)) {
			continue
		}
		key := bar.Key()
		if previous, ok := latest[key]; !ok || bar.Revision >= previous.Revision {
			latest[key] = bar
		}
	}
	if limited != nil {
		if limited.N == 0 {
			return errors.New("decoded derived source exceeds byte limit")
		}
		*budget[0] = limited.N - 1
	}
	return scanner.Err()
}

func sortedBars(latest map[string]domain.Bar) []domain.Bar {
	bars := make([]domain.Bar, 0, len(latest))
	for _, bar := range latest {
		bars = append(bars, bar)
	}
	sort.Slice(bars, func(i, j int) bool {
		return bars[i].OpenTime.Before(bars[j].OpenTime)
	})
	return bars
}

func (s *Store) dayPath(instrumentID, timeframe string, at time.Time) string {
	day := at.UTC()
	return filepath.Join(
		s.root,
		"market",
		safeComponent(instrumentID),
		safeComponent(timeframe),
		fmt.Sprintf("%04d", day.Year()),
		fmt.Sprintf("%02d", int(day.Month())),
		day.Format("2006-01-02")+".jsonl",
	)
}

var historyPathReplacer = strings.NewReplacer("/", "_", "\\", "_", ":", "_")

func safeComponent(value string) string {
	component := historyPathReplacer.Replace(value)
	// filepath.Join interprets "." and ".." as navigation rather than
	// literal instrument/timeframe directory names. Keep even malformed
	// public history queries confined to the canonical market subtree.
	// Existing NSE:/QNEXT: instrument paths are unchanged.
	switch component {
	case ".":
		return "__qnext_dot__"
	case "..":
		return "__qnext_dotdot__"
	default:
		return component
	}
}

func fromBar(bar domain.Bar) barRecord {
	createdAt := bar.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	correctedAt := bar.CorrectedAt.UTC()
	if bar.Corrected && correctedAt.IsZero() {
		correctedAt = time.Now().UTC()
	}
	return barRecord{
		Schema:              barRecordSchema,
		InstrumentID:        bar.InstrumentID,
		Timeframe:           bar.Timeframe,
		OpenTimeMS:          bar.OpenTime.UTC().UnixMilli(),
		CloseTimeMS:         bar.CloseTime.UTC().UnixMilli(),
		Open:                bar.Open,
		High:                bar.High,
		Low:                 bar.Low,
		Close:               bar.Close,
		Volume:              bar.Volume,
		VolumeSource:        bar.VolumeSource,
		VolumeStatus:        bar.VolumeStatus,
		Final:               bar.Final,
		Revision:            bar.Revision,
		AuthorityProvider:   bar.AuthorityProvider,
		Quality:             bar.Quality,
		Recovered:           bar.Recovered,
		Corrected:           bar.Corrected,
		CarryForward:        bar.CarryForward,
		CandleEngineVersion: bar.CandleEngineVersion,
		SyntheticVersion:    bar.SyntheticVersion,
		SourceExpiry:        bar.SourceExpiry,
		SourceSequence:      bar.SourceSequence,
		CreatedAtMS:         createdAt.UnixMilli(),
		CorrectedAtMS:       unixMilliOrZero(correctedAt),
	}
}

func (r barRecord) toBar() domain.Bar {
	return domain.Bar{
		InstrumentID:        r.InstrumentID,
		Timeframe:           r.Timeframe,
		OpenTime:            time.UnixMilli(r.OpenTimeMS).UTC(),
		CloseTime:           time.UnixMilli(r.CloseTimeMS).UTC(),
		Open:                r.Open,
		High:                r.High,
		Low:                 r.Low,
		Close:               r.Close,
		Volume:              r.Volume,
		VolumeSource:        r.VolumeSource,
		VolumeStatus:        r.VolumeStatus,
		Final:               r.Final,
		Revision:            r.Revision,
		AuthorityProvider:   r.AuthorityProvider,
		Quality:             r.Quality,
		Recovered:           r.Recovered,
		Corrected:           r.Corrected,
		CarryForward:        r.CarryForward,
		CandleEngineVersion: r.CandleEngineVersion,
		SyntheticVersion:    r.SyntheticVersion,
		SourceExpiry:        r.SourceExpiry,
		SourceSequence:      r.SourceSequence,
		CreatedAt:           timeFromMilli(r.CreatedAtMS),
		CorrectedAt:         timeFromMilli(r.CorrectedAtMS),
	}
}

func unixMilliOrZero(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UTC().UnixMilli()
}

func timeFromMilli(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value).UTC()
}

func (s *Store) PermanentHistoryActive() bool {
	return s != nil && s.permanentHistory
}

func (s *Store) IndependentAdmissionActive() bool {
	return s != nil && s.admission != nil
}
