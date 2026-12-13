package history

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type admissionWatermark struct {
	info os.FileInfo
	high time.Time
}

// CommitAdmissionBar is the durable, idempotent apply contract for a recovery
// journal. Before startup, all other writers and maintenance must be stopped.
// During explicitly enabled live admission, the Store serializes ordinary
// synchronous writers and replay. External writers remain prohibited.
func (s *Store) CommitAdmissionBar(bar domain.Bar) error {
	if s == nil || s.root == "" || s.omission != nil {
		return errors.New("durable admission replay requires an ordinary history store")
	}
	if s.admission != nil {
		s.admissionMu.Lock()
		defer s.admissionMu.Unlock()
		if err := s.admission.VerifyCanonical(); err != nil {
			return err
		}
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
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return errors.New("unsafe admission replay file")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	at := bar.OpenTime.UTC().Truncate(time.Millisecond)
	known, cached := s.admissionWatermarks[path]
	cached = cached && sameDerivedFile(known.info, info)
	high := known.high
	// A proven high-water mark plus an unchanged inode/size/mtime lets new
	// chronological finals avoid a full day scan. Older corrections and
	// externally modified files always use the exact durable record scan.
	var existing domain.Bar
	var found bool
	if !cached || !at.After(high) {
		from, to := at, at.Add(time.Millisecond)
		full := s.admission != nil && !cached
		if full {
			from, to = time.Time{}, time.Time{}
			high = time.Time{}
		}
		budget := int64(128 * 1024 * 1024)
		latest, err := s.scanDayDiskWindow(path, from, to, &budget)
		if err != nil {
			return err
		}
		for key, candidate := range latest {
			if candidate.InstrumentID != bar.InstrumentID || candidate.Timeframe != bar.Timeframe {
				return errors.New("conflicting admission replay identity")
			}
			if full && candidate.OpenTime.After(high) {
				high = candidate.OpenTime
			}
			if key == bar.Key() {
				existing, found = candidate, true
			}
		}
		after, err := os.Lstat(path)
		if err != nil && !os.IsNotExist(err) || !sameDerivedFile(info, after) {
			return errors.New("admission partition changed during verification")
		}
	}
	appendRecord := !found || existing.Revision < bar.Revision
	if found && existing.Revision == bar.Revision {
		want, have := fromBar(bar), fromBar(existing)
		if bar.CreatedAt.IsZero() {
			want.CreatedAtMS = have.CreatedAtMS
		}
		if bar.CorrectedAt.IsZero() {
			want.CorrectedAtMS = have.CorrectedAtMS
		}
		if want != have {
			return fmt.Errorf("conflicting equal-revision admission record: %s", bar.Key())
		}
	}
	if appendRecord {
		if err := s.appendBarDisk(bar); err != nil {
			return err
		}
	}
	// The append itself fsyncs the file. An unchanged, previously synced
	// partition needs no repeat ancestor sync on every chronological bar.
	if !cached {
		if err := syncAdmissionPath(root, path); err != nil {
			return err
		}
	}
	if s.admission != nil {
		if err := s.admission.VerifyCanonical(); err != nil {
			return err
		}
		after, err := os.Lstat(path)
		if err != nil || !after.Mode().IsRegular() || (cached && !os.SameFile(info, after)) {
			return errors.New("admission partition identity changed")
		}
		if at.After(high) {
			high = at
		}
		if len(s.admissionWatermarks) >= 64 {
			clear(s.admissionWatermarks)
		}
		s.admissionWatermarks[path] = admissionWatermark{info: after, high: high}
	}
	if appendRecord {
		s.observeAcceptedBar(bar)
	}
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
