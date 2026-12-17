package research

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

const researchStoreMaxOpenFiles = 8

var errIncompleteResearchTail = errors.New("research journal has an unterminated record; offline recovery required")

// JSONLStore is the shared durable append sink for research datasets. It keeps
// daily files open between snapshots, serializes writes, and fsyncs every
// append so the storage optimization does not weaken durability semantics.
type JSONLStore struct {
	root string

	mu      sync.Mutex
	files   map[string]*os.File
	closed  bool
	openDay string
}

func NewJSONLStore(root string) (*JSONLStore, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("research storage root is required")
	}
	return &JSONLStore{
		root:  root,
		files: make(map[string]*os.File),
	}, nil
}

func (s *JSONLStore) Append(relativePath string, payload []byte) error {
	if len(payload) == 0 {
		return nil
	}
	if payload[len(payload)-1] != '\n' {
		return errors.New("research append requires newline-terminated records")
	}
	clean := filepath.Clean(relativePath)
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return errors.New("research storage path must stay below storage root")
	}

	now := time.Now().UTC()
	var historical bool
	if retention.Enabled() {
		parts := strings.Split(filepath.ToSlash(clean), "/")
		if len(parts) == 6 && parts[0] == "research" && (parts[1] == "synthetic" || parts[1] == "options") {
			day, err := time.Parse("2006-01-02.jsonl", parts[5])
			if err != nil || day.Format("2006/01") != parts[3]+"/"+parts[4] {
				return errors.New("invalid research partition")
			}
			if day.Before(retention.Cutoff(now)) {
				return errors.New("research partition is outside rolling 30-day retention")
			}
			unlock, err := retention.LockClosed(s.root, day, now)
			if err != nil {
				return err
			}
			defer unlock()
			if day.Before(retention.Cutoff(time.Now())) {
				return errors.New("research partition is outside rolling 30-day retention")
			}
			historical = day.Before(now.Truncate(24 * time.Hour))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("research storage is closed")
	}

	if retention.Enabled() && s.openDay != now.Format("2006-01-02") {
		if err := s.closeFilesLocked(); err != nil {
			return err
		}
		s.openDay = now.Format("2006-01-02")
	}
	path := filepath.Join(s.root, clean)
	file := s.files[path]
	firstAppend := file == nil
	if firstAppend {
		if len(s.files) >= researchStoreMaxOpenFiles {
			if err := s.closeFilesLocked(); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		opened, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o640)
		if err != nil {
			return err
		}
		file = opened
		s.files[path] = file
	}

	if historical {
		// Do not keep an old partition open after the append.
		defer func() {
			_ = file.Close()
			delete(s.files, path)
		}()
	}
	err := appendResearchRecords(file, payload)
	if err == nil && firstAppend {
		// A file fsync does not make a newly created partition's directory
		// entries durable. Do this once per open, before acknowledging data.
		err = syncResearchParents(s.root, filepath.Dir(path))
	}
	if err != nil && !historical {
		// Do not reuse a handle after an ambiguous or partial append. A
		// subsequent attempt must validate the existing record boundary.
		_ = file.Close()
		delete(s.files, path)
	}
	return err
}

func checkResearchTail(file *os.File, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("research journal requires a regular file")
	}
	if info.Size() == 0 {
		return nil
	}
	var tail [1]byte
	if _, err := file.ReadAt(tail[:], info.Size()-1); err != nil {
		return err
	}
	if tail[0] != '\n' {
		return errIncompleteResearchTail
	}
	return nil
}

func appendResearchRecords(file *os.File, payload []byte) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err := checkResearchTail(file, info); err != nil {
		return err
	}
	written, err := file.Write(payload)
	if err != nil {
		return err
	}
	if written != len(payload) {
		return io.ErrShortWrite
	}
	return file.Sync()
}

func syncResearchParents(root, dir string) error {
	root = filepath.Clean(root)
	for {
		file, err := os.Open(dir)
		if err != nil {
			return err
		}
		if err := errors.Join(file.Sync(), file.Close()); err != nil {
			return err
		}
		if dir == root {
			return nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return errors.New("research sync escaped storage root")
		}
		dir = parent
	}
}

func (s *JSONLStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.closeFilesLocked()
}

func (s *JSONLStore) closeFilesLocked() error {
	var result error
	for path, file := range s.files {
		if err := file.Sync(); err != nil {
			result = errors.Join(result, err)
		}
		if err := file.Close(); err != nil {
			result = errors.Join(result, err)
		}
		delete(s.files, path)
	}
	return result
}
