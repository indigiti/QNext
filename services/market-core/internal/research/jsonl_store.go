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
	if file == nil {
		if len(s.files) >= researchStoreMaxOpenFiles {
			if err := s.closeFilesLocked(); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		opened, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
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
	written, err := file.Write(payload)
	if err != nil {
		return err
	}
	if written != len(payload) {
		return io.ErrShortWrite
	}
	return file.Sync()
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
