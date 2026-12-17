package history

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// MaterializeLiveReference is an offline rollback operation. The caller
// must stop all writers/supervisors and own the storage maintenance lock.
// It preserves every physical revision and the original proof as evidence.
// Only after full normalized parity and fsync is the active proof unlinked.
func (s *Store) MaterializeLiveReference(id, tf string, day time.Time) (int, error) {
	if s == nil || s.root == "" || s.admission != nil || s.omission != nil || id == "" ||
		day.IsZero() || !day.Equal(day.UTC().Truncate(24*time.Hour)) {
		return 0, errors.New("materialization requires an ordinary offline store and UTC day")
	}
	if _, ok := liveDependencySource(tf); !ok {
		return 0, errors.New("unsupported materialization timeframe")
	}
	root, err := filepath.Abs(s.root)
	if err != nil {
		return 0, err
	}
	path, err := filepath.Abs(s.dayPath(id, tf, day))
	if err != nil {
		return 0, err
	}
	real, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || real != filepath.Dir(path) {
		return 0, errors.New("unsafe materialization directory")
	}
	refPath := path + ".ref"
	identity, ref, err := admissionPartitionIdentity(path)
	if err != nil || ref == nil {
		return 0, errors.New("materialization partition unavailable")
	}
	raw, err := readHistoryReference(refPath)
	if err != nil || !isLiveDependencyReference(raw) {
		return 0, errors.New("live dependency reference unavailable")
	}
	base, err := s.readLiveDependencyDay(id, tf, day, raw)
	if err != nil {
		return 0, err
	}
	after, afterRef, err := admissionPartitionIdentity(path)
	if err != nil || !identity.equal(after) || !sameDerivedFile(ref, afterRef) {
		return 0, errors.New("materialization partition changed during proof recovery")
	}
	budget := int64(128 * 1024 * 1024)
	physical, err := s.scanDayDiskWindow(path, time.Time{}, time.Time{}, &budget)
	if err != nil {
		return 0, err
	}
	expected := make(map[string]domain.Bar, len(base)+len(physical))
	var missing []domain.Bar
	for key, bar := range base {
		expected[key] = bar
		if prior, ok := physical[key]; !ok || prior.Revision < bar.Revision {
			missing = append(missing, bar)
		}
	}
	for key, bar := range physical {
		if bar.InstrumentID != id || bar.Timeframe != tf || !bar.Final ||
			!bar.OpenTime.UTC().Truncate(24*time.Hour).Equal(day) {
			return 0, errors.New("materialization overlay identity mismatch")
		}
		if old, ok := expected[key]; !ok || bar.Revision >= old.Revision {
			expected[key] = bar
		}
	}
	after, afterRef, err = admissionPartitionIdentity(path)
	if err != nil || !identity.equal(after) || !sameDerivedFile(ref, afterRef) {
		return 0, errors.New("materialization partition changed")
	}
	// Preflight any existing backup before modifying physical history.
	backup := refPath + ".rollback"
	if info, err := os.Lstat(backup); err == nil {
		if !info.Mode().IsRegular() || !os.SameFile(ref, info) {
			return 0, errors.New("rollback evidence already exists")
		}
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].OpenTime.Before(missing[j].OpenTime) })
	for offset := 0; offset < len(missing); offset += MaxRecoveryBatch {
		end := min(offset+MaxRecoveryBatch, len(missing))
		if err := s.appendPhysicalBatchWithLock(missing[offset:end], true); err != nil {
			return 0, err
		}
	}
	budget = 128 * 1024 * 1024
	got, err := s.scanDayDiskWindow(path, time.Time{}, time.Time{}, &budget)
	if err != nil {
		return 0, err
	}
	wantDigest, err := HistoryBarsDigest(sortedBars(expected))
	if err != nil {
		return 0, err
	}
	gotDigest, err := HistoryBarsDigest(sortedBars(got))
	if err != nil || wantDigest != gotDigest {
		return 0, errors.New("materialization physical parity mismatch")
	}
	after, afterRef, err = admissionPartitionIdentity(path)
	if err != nil || !sameDerivedFile(ref, afterRef) {
		return 0, errors.New("materialization reference changed")
	}
	for _, name := range []string{path, path + ".gz"} {
		if _, err := os.Lstat(name); err == nil {
			if err := syncAdmissionPath(root, name); err != nil {
				return 0, err
			}
		} else if !os.IsNotExist(err) {
			return 0, err
		}
	}
	if err := os.Link(refPath, backup); err != nil {
		if info, statErr := os.Lstat(backup); statErr != nil || !os.SameFile(ref, info) {
			return 0, err
		}
	}
	if err := syncAdmissionPath(root, backup); err != nil {
		return 0, err
	}
	if err := os.Remove(refPath); err != nil {
		return 0, err
	}
	if err := syncAdmissionPath(root, filepath.Dir(refPath)); err != nil {
		return 0, err
	}
	return len(missing), nil
}
