//go:build linux

// Package admission implements a bounded durable inbox. A caller must
// establish exclusive history authority and durable replay before activation.
package admission

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

const (
	maxRecordBytes = 64 * 1024
	maxCapacity    = 4096
	recordSchema   = "QNEXT.ADMISSION/1"
)

var (
	ErrFull = errors.New("durable admission journal is full")
	ErrBusy = errors.New("durable admission journal already has an owner")
)

type entry struct {
	Schema   string          `json:"schema"`
	Sequence uint64          `json:"sequence"`
	Payload  json.RawMessage `json:"bar"`
	SHA256   string          `json:"sha256"`
}

type Journal struct {
	mu               sync.Mutex
	replayMu         sync.Mutex
	root             string
	dir              *os.File
	owner            *os.File
	capacity         int
	pending          []uint64
	next             uint64
	failed           error
	closed           bool
	permanentHistory bool
	canonicalRoot    string
	canonicalInfo    os.FileInfo
}

// Open requires two existing, non-overlapping, real directories on different
// devices. Different st_dev values do not prove independent physical storage;
// the operator must separately verify failure-domain isolation.
func Open(root, canonicalRoot string, capacity int) (*Journal, error) {
	return openJournal(root, canonicalRoot, capacity, false)
}

func directory(path string) (string, os.FileInfo, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || path == "" {
		return "", nil, errors.New("journal directory is required")
	}
	real, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", nil, err
	}
	if real != absolute || absolute == string(os.PathSeparator) {
		return "", nil, errors.New("journal requires a real, non-root directory")
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, errors.New("journal requires an existing directory")
	}
	return absolute, info, nil
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+string(os.PathSeparator)) ||
		strings.HasPrefix(b, a+string(os.PathSeparator))
}

func openJournal(root, canonicalRoot string, capacity int, fixtureSameDevice bool) (*Journal, error) {
	if capacity < 1 || capacity > maxCapacity {
		return nil, errors.New("journal capacity must be 1..4096")
	}
	root, info, err := directory(root)
	if err != nil {
		return nil, err
	}
	canonical, canonicalInfo, err := directory(canonicalRoot)
	if err != nil {
		return nil, err
	}
	if overlaps(root, canonical) || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("journal must be separate and not group/world writable")
	}
	if !fixtureSameDevice && info.Sys().(*syscall.Stat_t).Dev == canonicalInfo.Sys().(*syscall.Stat_t).Dev {
		return nil, errors.New("journal and canonical history must be on different devices")
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	owner, err := os.OpenFile(filepath.Join(root, "owner.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		_ = dir.Close()
		return nil, err
	}
	j := &Journal{root: root, dir: dir, owner: owner, capacity: capacity, next: 1,
		permanentHistory: retention.PermanentMarketHistory(canonicalRoot),
		canonicalRoot:    canonical, canonicalInfo: canonicalInfo}
	ok := false
	defer func() {
		if !ok {
			_ = j.Close()
		}
	}()
	lockInfo, err := owner.Stat()
	if err != nil || !lockInfo.Mode().IsRegular() || lockInfo.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New("invalid journal owner lock")
	}
	if err := syscall.Flock(int(owner.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	// Bound startup work, even if the directory was filled externally.
	entries, err := dir.ReadDir(capacity + 2)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > capacity+1 {
		return nil, ErrFull
	}
	for _, item := range entries {
		if item.Name() == "owner.lock" {
			continue
		}
		seq, err := strconv.ParseUint(strings.TrimSuffix(item.Name(), ".json"), 10, 64)
		if err != nil || seq == 0 || item.Name() != filename(seq) {
			// An interrupted pre-publication temp file is unacknowledged.
			// Preserve it for explicit offline inspection, never auto-delete.
			return nil, fmt.Errorf("unexpected journal entry %q; offline inspection required", item.Name())
		}
		if _, err := j.read(seq); err != nil {
			return nil, err
		}
		j.pending = append(j.pending, seq)
	}
	sort.Slice(j.pending, func(i, k int) bool { return j.pending[i] < j.pending[k] })
	if len(j.pending) > 0 {
		j.next = j.pending[len(j.pending)-1] + 1
	}
	if j.next == 0 {
		return nil, errors.New("journal sequence exhausted")
	}
	if err := j.bindCanonicalRoot(); err != nil {
		return nil, err
	}
	if err := dir.Sync(); err != nil {
		return nil, err
	}
	ok = true
	return j, nil
}

// Bind the existing stable owner inode to the canonical destination before
// acknowledging any new records. An unbound legacy nonempty journal cannot
// prove its destination; preserve it for explicit offline recovery.
func (j *Journal) bindCanonicalRoot() error {
	want := fmt.Sprintf("QNEXT.ADMISSION.ROOT/1\n%s\n%d\n", j.canonicalRoot, j.canonicalInfo.Sys().(*syscall.Stat_t).Ino)
	raw, err := io.ReadAll(io.LimitReader(j.owner, 8193))
	if err != nil || len(raw) > 8192 || len(want) > 8192 {
		return errors.New("invalid journal destination binding")
	}
	if len(raw) != 0 {
		if string(raw) != want {
			return errors.New("journal canonical destination mismatch")
		}
		return nil
	}
	if len(j.pending) != 0 {
		return errors.New("unbound legacy journal requires offline recovery")
	}
	n, err := j.owner.WriteAt([]byte(want), 0)
	if err != nil {
		return err
	}
	if n != len(want) {
		return io.ErrShortWrite
	}
	return j.owner.Sync()
}

// The primary mount may disappear while the independent device is accepting
// bars. Check identity before applying, not before independent admission.
func (j *Journal) VerifyCanonical() error {
	return j.verifyCanonicalRoot()
}

func (j *Journal) verifyCanonicalRoot() error {
	_, info, err := directory(j.canonicalRoot)
	if err != nil || !os.SameFile(info, j.canonicalInfo) {
		return errors.New("journal canonical storage identity changed")
	}
	return nil
}

func filename(seq uint64) string { return fmt.Sprintf("%020d.json", seq) }

func validBar(bar domain.Bar) bool {
	return bar.Final && bar.InstrumentID != "" && bar.Timeframe != "" && !bar.OpenTime.IsZero()
}

func encode(seq uint64, bar domain.Bar) ([]byte, error) {
	if !validBar(bar) {
		return nil, errors.New("journal accepts finalized identified bars only")
	}
	payload, err := json.Marshal(bar)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	data, err := json.Marshal(entry{Schema: recordSchema, Sequence: seq, Payload: payload, SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		return nil, err
	}
	if len(data) > maxRecordBytes {
		return nil, errors.New("journal record exceeds size bound")
	}
	return data, nil
}

func (j *Journal) read(seq uint64) (domain.Bar, error) {
	file, err := os.OpenFile(filepath.Join(j.root, filename(seq)), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return domain.Bar{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return domain.Bar{}, err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > maxRecordBytes {
		return domain.Bar{}, errors.New("invalid journal record file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRecordBytes+1))
	if err != nil {
		return domain.Bar{}, err
	}
	var item entry
	if len(data) > maxRecordBytes || json.Unmarshal(data, &item) != nil || item.Schema != recordSchema || item.Sequence != seq {
		return domain.Bar{}, errors.New("invalid journal record envelope")
	}
	sum := sha256.Sum256(item.Payload)
	var bar domain.Bar
	if item.SHA256 != hex.EncodeToString(sum[:]) || json.Unmarshal(item.Payload, &bar) != nil || !validBar(bar) {
		return domain.Bar{}, errors.New("invalid journal record payload or checksum")
	}
	return bar, nil
}

func (j *Journal) usable() error {
	if j.closed {
		return errors.New("journal is closed")
	}
	if j.failed != nil {
		return j.failed
	}
	info, err := j.dir.Stat()
	_, current, pathErr := directory(j.root)
	if err != nil || pathErr != nil || !os.SameFile(info, current) {
		return errors.New("independent journal storage identity changed")
	}
	owner, err := j.owner.Stat()
	currentOwner, pathErr := os.Lstat(filepath.Join(j.root, "owner.lock"))
	if err != nil || pathErr != nil || !os.SameFile(owner, currentOwner) {
		return errors.New("independent journal owner identity changed")
	}
	return nil
}

// Admit acknowledges only after file fsync, atomic publication and directory
// fsync. A publication whose durability is ambiguous latches the journal;
// restart validation is required, not blind admission of a later record.
func (j *Journal) Admit(bar domain.Bar) error {
	if !j.permanentHistory && retention.Enabled() && retention.FullyExpired(bar.Timeframe, bar.OpenTime, time.Now()) {
		return errors.New("admission outside rolling retention")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.usable(); err != nil {
		return err
	}
	if len(j.pending) >= j.capacity {
		return ErrFull
	}
	if j.next == 0 || j.next == ^uint64(0) {
		return errors.New("journal sequence exhausted")
	}
	data, err := encode(j.next, bar)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(j.root, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	n, err := temp.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = temp.Sync()
	}
	err = errors.Join(err, temp.Close())
	if err != nil {
		return err
	}
	target := filepath.Join(j.root, filename(j.next))
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		j.failed = errors.New("journal publication target already exists or is inaccessible")
		return j.failed
	}
	if err := j.usable(); err != nil {
		j.failed = err
		return err
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return err
	}
	if err := j.dir.Sync(); err != nil {
		j.failed = fmt.Errorf("ambiguous journal publication: %w", err)
		return j.failed
	}
	if err := j.usable(); err != nil {
		j.failed = err
		return err
	}
	j.pending = append(j.pending, j.next)
	j.next++
	return nil
}

// ReplayOne delivers the oldest record. apply must be an idempotent, ordered
// canonical commit, including durable parent directories, under the same
// exclusive authority. It must not call back into this journal. Failure
// retains the record. A crash after apply but before removal can replay it.
func (j *Journal) ReplayOne(apply func(domain.Bar) error) (bool, error) {
	return j.replayOne(apply, false)
}

// ReplayOneStrict never expires an admitted record implicitly. Offline
// recovery must either commit it durably or retain it for explicit review.
func (j *Journal) ReplayOneStrict(apply func(domain.Bar) error) (bool, error) {
	return j.replayOne(apply, true)
}

func (j *Journal) replayOne(apply func(domain.Bar) error, strict bool) (bool, error) {
	// Only one canonical replay can run at once, but a failed or blocked
	// primary device must not hold the independent device's admission lock.
	j.replayMu.Lock()
	defer j.replayMu.Unlock()
	j.mu.Lock()
	if err := j.usable(); err != nil {
		j.mu.Unlock()
		return false, err
	}
	if len(j.pending) == 0 {
		j.mu.Unlock()
		return false, nil
	}
	if apply == nil {
		j.mu.Unlock()
		return false, errors.New("durable canonical apply is required")
	}
	seq := j.pending[0]
	bar, err := j.read(seq)
	if err != nil {
		j.failed = err
		j.mu.Unlock()
		return false, err
	}
	j.mu.Unlock()
	// An expired admitted record is intentionally retired, not replayed into
	// a deleted partition. All retained records still require durable apply.
	if strict || j.permanentHistory || !retention.Enabled() || !retention.FullyExpired(bar.Timeframe, bar.OpenTime, time.Now()) {
		if err := j.verifyCanonicalRoot(); err != nil {
			return false, err
		}
		if err := apply(bar); err != nil {
			return false, err
		}
		if err := j.verifyCanonicalRoot(); err != nil {
			return false, err
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.usable(); err != nil {
		// A concurrent admission may have latched an ambiguous publication.
		// Retain the applied head as evidence for idempotent restart replay.
		return false, err
	}
	if err := os.Remove(filepath.Join(j.root, filename(seq))); err != nil {
		j.failed = err
		return false, err
	}
	if err := j.dir.Sync(); err != nil {
		j.failed = fmt.Errorf("ambiguous journal acknowledgement: %w", err)
		return false, j.failed
	}
	j.pending = j.pending[1:]
	return true, nil
}

func (j *Journal) Pending() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.pending)
}

func (j *Journal) Close() error {
	j.replayMu.Lock()
	defer j.replayMu.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	j.closed = true
	return errors.Join(j.dir.Close(), j.owner.Close())
}
