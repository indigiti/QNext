package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

const retiredDaySchema = "QNEXT.HISTORY.RETIRED/1"

type retiredDayReference struct {
	Schema string `json:"schema"`
	SHA256 string `json:"sha256"` // SHA-256 of the compressed archive bytes.
	Bytes int64 `json:"bytes"`
}

// readRetiredDay reads the original, exact archive from a configured backup
// filesystem. A reference is never treated as a missing day. All callers of
// Store, including repair jobs and long-range readers, see the same base.
func (s *Store) readRetiredDay(path string, latest map[string]domain.Bar) (bool, error) {
	refPath := path + ".ref"
	info, err := os.Lstat(refPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return false, errors.New("unsafe retired history reference")
	}
	raw, err := os.ReadFile(refPath)
	if err != nil {
		return false, err
	}
	var ref retiredDayReference
	if err := json.Unmarshal(raw, &ref); err != nil || ref.Schema != retiredDaySchema ||
		ref.Bytes <= 0 || ref.Bytes > 32*1024*1024 || len(ref.SHA256) != 64 {
		return false, errors.New("invalid retired history reference")
	}
	if _, err := hex.DecodeString(ref.SHA256); err != nil {
		return false, errors.New("invalid retired history checksum")
	}
	config := filepath.Join(filepath.Dir(s.root), "config", "candle-backup-root")
	configInfo, err := os.Lstat(config)
	if err != nil || !configInfo.Mode().IsRegular() || configInfo.Size() > 4096 {
		return false, errors.New("retired history backup configuration unavailable")
	}
	value, err := os.ReadFile(config)
	if err != nil {
		return false, err
	}
	base := strings.TrimSpace(string(value))
	if !filepath.IsAbs(base) || filepath.Clean(base) != base || base == string(filepath.Separator) {
		return false, errors.New("invalid retired history backup root")
	}
	resolved, err := filepath.EvalSymlinks(base)
	if err != nil || resolved != base {
		return false, errors.New("retired history backup mount unavailable")
	}
	relative, err := filepath.Rel(filepath.Join(s.root, "market"), path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false, errors.New("invalid retired history path")
	}
	archive := filepath.Join(base, "market", relative+".gz")
	resolved, err = filepath.EvalSymlinks(archive)
	if err != nil || resolved != archive {
		return false, errors.New("retired history archive unavailable")
	}
	file, err := os.Open(archive)
	if err != nil {
		return false, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != ref.Bytes {
		return false, errors.New("retired history archive size mismatch")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, ref.Bytes+1)); err != nil {
		return false, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != ref.SHA256 {
		return false, errors.New("retired history archive checksum mismatch")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	if err := scanHistoryFile(file, true, latest); err != nil {
		return false, fmt.Errorf("decode retired history: %w", err)
	}
	return true, nil
}
