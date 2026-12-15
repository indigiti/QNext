package retention

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// DependencyCutover loads the same startup policy for both live writers.
// An invalid policy holds omission, not ordinary recording. Environment
// settings remain the fallback for older installations using "inherit".
func DependencyCutover(root string) (bool, time.Time, error) {
	config := filepath.Join(filepath.Dir(filepath.Clean(root)), "config")
	path := filepath.Join(config, "storage-policy.json")
	if info, err := os.Lstat(config); err == nil && !info.IsDir() {
		return true, time.Time{}, errors.New("unsafe storage policy directory")
	} else if err != nil && !os.IsNotExist(err) {
		return true, time.Time{}, err
	}
	value := "inherit"
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() > 8192 {
			return true, time.Time{}, errors.New("unsafe storage policy file")
		}
		f, err := os.Open(path)
		if err != nil {
			return true, time.Time{}, err
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			return true, time.Time{}, errors.New("storage policy changed during read")
		}
		raw, err := io.ReadAll(io.LimitReader(f, 8193))
		if err != nil || len(raw) > 8192 {
			return true, time.Time{}, errors.New("storage policy unreadable")
		}
		var policy struct {
			Schema string          `json:"schema"`
			From   json.RawMessage `json:"canonical_dependency_from_utc"`
		}
		if json.Unmarshal(raw, &policy) != nil || policy.Schema != "QNEXT.STORAGE.POLICY/1" {
			return true, time.Time{}, errors.New("invalid storage policy")
		}
		if len(policy.From) > 0 {
			if string(policy.From) == "null" || json.Unmarshal(policy.From, &value) != nil {
				return true, time.Time{}, errors.New("invalid canonical dependency policy")
			}
		}
	} else if !os.IsNotExist(err) {
		return true, time.Time{}, err
	}
	if value == "inherit" {
		if os.Getenv("QNEXT_PERMANENT_DEPENDENCY_OMISSION") != "1" {
			return false, time.Time{}, nil
		}
		value = os.Getenv("QNEXT_PERMANENT_DEPENDENCY_FROM_UTC")
	} else if value == "off" {
		return false, time.Time{}, nil
	}
	from, err := time.Parse("2006-01-02", value)
	if err != nil || from.Format("2006-01-02") != value {
		return true, time.Time{}, errors.New("invalid canonical dependency cutover date")
	}
	return true, from, nil
}
