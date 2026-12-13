package history

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// CommitAdmissionBar is the durable, idempotent apply contract for a recovery
// journal. Use only with exclusive history authority: all other producers
// and maintenance must be stopped. The caller owns that lifecycle lock.
// This is intentionally not an automatic live writer or an omission path.
func (s *Store) CommitAdmissionBar(bar domain.Bar) error {
	if s == nil || s.root == "" || s.omission != nil {
		return errors.New("durable admission replay requires an ordinary history store")
	}
	if s.admission != nil {
		s.admissionMu.Lock()
		defer s.admissionMu.Unlock()
	}
	if err := validateBar(bar); err != nil {
		return err
	}
	if s.writeExpired(bar, time.Now()) {
		return ErrHistoryExpired
	}
	root, err := filepath.Abs(s.root)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return errors.New("durable admission replay requires a real storage root")
	}
	path, err := filepath.Abs(s.dayPath(bar.InstrumentID, bar.Timeframe, bar.OpenTime))
	if err != nil {
		return err
	}
	// Archived or retired bases require their separate repair contract.
	for _, suffix := range []string{".gz", ".ref"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return errors.New("durable admission replay does not modify archived partitions")
		}
	}
	// Reject unsafe existing directory components before creating anything.
	for dir := filepath.Dir(path); dir != root; dir = filepath.Dir(dir) {
		if dir == filepath.Dir(dir) {
			return errors.New("durable admission replay escaped storage root")
		}
		info, err := os.Lstat(dir)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && !info.IsDir() {
			return errors.New("unsafe admission replay directory")
		}
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New("unsafe admission replay file")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	// Bound decoded bytes and retain only this candle. Reading the durable
	// file rather than the optimistic cache is essential after a crash.
	budget := int64(128 * 1024 * 1024)
	latest, err := s.scanDayDiskWindow(path, bar.OpenTime.UTC().Truncate(time.Millisecond),
		bar.OpenTime.UTC().Truncate(time.Millisecond).Add(time.Millisecond), &budget)
	if err != nil {
		return err
	}
	for key, existing := range latest {
		if key != bar.Key() {
			return errors.New("conflicting admission replay identity")
		}
		if existing.Revision > bar.Revision {
			// Never undo a durable newer correction.
			return syncAdmissionPath(root, path)
		}
		if existing.Revision == bar.Revision {
			want, have := fromBar(bar), fromBar(existing)
			// Old callers may leave creation/correction times unspecified.
			// The persisted timestamps then belong to the first commit.
			if bar.CreatedAt.IsZero() {
				want.CreatedAtMS = have.CreatedAtMS
			}
			if bar.CorrectedAt.IsZero() {
				want.CorrectedAtMS = have.CorrectedAtMS
			}
			if want != have {
				return fmt.Errorf("conflicting equal-revision admission record: %s", key)
			}
			return syncAdmissionPath(root, path)
		}
	}
	if err := s.appendBarDisk(bar); err != nil {
		return err
	}
	if err := syncAdmissionPath(root, path); err != nil {
		return err
	}
	s.observeAcceptedBar(bar)
	return nil
}

// A successful fsync on the JSONL file alone is not enough when a crash
// could lose the newly created directory entry. Sync every parent before
// allowing the independent journal to remove its acknowledged record.
func syncAdmissionPath(root, path string) error {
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
			return errors.New("admission replay sync escaped storage root")
		}
		path = parent
	}
}
