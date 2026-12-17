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
	info derivedSourceIdentity
	ref  os.FileInfo
	high time.Time
}

// CommitAdmissionBar is the durable, idempotent apply contract for a recovery
// journal. Before startup, all other writers and maintenance must be stopped.
// During explicitly enabled live admission, the Store serializes ordinary
// synchronous writers and replay. External writers remain prohibited.
func (s *Store) CommitAdmissionBar(bar domain.Bar) error {
	return s.commitAdmissionBar(bar, false)
}

// CommitAdmissionBarOffline requires the exclusive storage maintenance
// lock and stopped producers. Avoid taking a nested shared retention lock.
func (s *Store) CommitAdmissionBarOffline(bar domain.Bar) error {
	return s.commitAdmissionBar(bar, true)
}

func (s *Store) commitAdmissionBar(bar domain.Bar, offlineLocked bool) error {
	if s == nil || s.root == "" || (s.omission != nil && !s.omission.permanent) {
		return errors.New("durable admission replay requires permanent proof-backed or physical history")
	}
	if offlineLocked && (s.admission != nil || s.omission != nil) {
		return errors.New("offline replay requires stopped ordinary store")
	}
	if s.admission != nil {
		start := s.persistStages[stageAdmissionLock].begin()
		s.admissionMu.Lock()
		s.persistStages[stageAdmissionLock].end(start)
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
	info, ref, err := admissionPartitionIdentity(path)
	if err != nil {
		return err
	}
	at := bar.OpenTime.UTC().Truncate(time.Millisecond)
	known, cached := s.admissionWatermarks[path]
	cached = cached && known.info.equal(info) && sameDerivedFile(known.ref, ref)
	high := known.high
	var existing domain.Bar
	var found bool
	if !cached || !at.After(high) {
		from, to := at, at.Add(time.Millisecond)
		full := s.admissionWatermarks != nil && !cached
		if full {
			from, to = time.Time{}, time.Time{}
			high = time.Time{}
		}
		// Validate compact base evidence before merging its physical
		// correction overlay. Never acknowledge a missing or corrupt base.
		var base map[string]domain.Bar
		if ref != nil {
			base, err = s.readRetiredDay(bar.InstrumentID, bar.Timeframe, at.Truncate(24*time.Hour), path)
			if err != nil {
				return err
			}
		}
		budget := int64(128 * 1024 * 1024)
		start := s.persistStages[stageReplayScan].begin()
		latest, err := s.scanDayDiskWindow(path, from, to, &budget)
		s.persistStages[stageReplayScan].end(start)
		if err != nil {
			return err
		}
		if base != nil {
			for key, candidate := range latest {
				if old, ok := base[key]; !ok || candidate.Revision >= old.Revision {
					base[key] = candidate
				}
			}
			latest = base
		}
		for key, candidate := range latest {
			if candidate.InstrumentID != bar.InstrumentID || candidate.Timeframe != bar.Timeframe ||
				!candidate.Final || !candidate.OpenTime.UTC().Truncate(24*time.Hour).Equal(at.Truncate(24*time.Hour)) {
				return errors.New("conflicting admission replay identity")
			}
			if full && candidate.OpenTime.After(high) {
				high = candidate.OpenTime
			}
			if key == bar.Key() {
				existing, found = candidate, true
			}
		}
		after, afterRef, err := admissionPartitionIdentity(path)
		if err != nil || !info.equal(after) || !sameDerivedFile(ref, afterRef) {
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
		var err error
		if offlineLocked {
			err = s.appendPhysicalBatchWithLock([]domain.Bar{bar}, true)
		} else {
			err = s.appendBarDisk(bar)
		}
		if err != nil {
			return err
		}
	}
	after, afterRef, err := admissionPartitionIdentity(path)
	if err != nil || (after.plain == nil && after.compressed == nil && afterRef == nil) {
		return errors.New("admission commit has no durable partition")
	}
	// A newly created overlay or reference requires ancestor fsync even
	// if another representation of the same partition was already synced.
	for _, item := range []struct {
		name          string
		before, after os.FileInfo
	}{
		{path, info.plain, after.plain},
		{path + ".gz", info.compressed, after.compressed},
		{path + ".ref", ref, afterRef},
	} {
		if item.before != nil && (item.after == nil || !os.SameFile(item.before, item.after)) {
			return errors.New("admission partition identity changed")
		}
		if item.after != nil && (!cached || item.before == nil) {
			start := s.persistStages[stageAncestorSync].begin()
			err := syncAdmissionPath(root, item.name)
			s.persistStages[stageAncestorSync].end(start)
			if err != nil {
				return err
			}
		}
	}
	if s.admission != nil {
		if err := s.admission.VerifyCanonical(); err != nil {
			return err
		}
	}
	if s.admissionWatermarks != nil {
		if at.After(high) {
			high = at
		}
		// A full cache must not invalidate every hot series on each new
		// partition. Bound memory and evict only one entry on insertion.
		if _, exists := s.admissionWatermarks[path]; !exists && len(s.admissionWatermarks) >= 256 {
			for key := range s.admissionWatermarks {
				delete(s.admissionWatermarks, key)
				break
			}
		}
		s.admissionWatermarks[path] = admissionWatermark{info: after, ref: afterRef, high: high}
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

func admissionPartitionIdentity(path string) (derivedSourceIdentity, os.FileInfo, error) {
	var identity derivedSourceIdentity
	var ref os.FileInfo
	for _, item := range []struct {
		name string
		info *os.FileInfo
	}{
		{path, &identity.plain}, {path + ".gz", &identity.compressed}, {path + ".ref", &ref},
	} {
		info, err := os.Lstat(item.name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return derivedSourceIdentity{}, nil, errors.New("unsafe admission replay partition")
		}
		*item.info = info
	}
	return identity, ref, nil
}
