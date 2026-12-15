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
	// Managed deployment has already checked exclusive shared ownership and
	// frozen the policy in the lifecycle receipt. Never reread a newer Admin
	// config mid-startup and bypass that gate.
	if os.Getenv("QNEXT_CANONICAL_POLICY_MANAGED") == "1" {
		return environmentDependencyCutover()
	}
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
		return environmentDependencyCutover()
	}
	if value == "off" {
		return false, time.Time{}, nil
	}
	// An explicit Admin request outside the managed supervisor must not
	// enable omission when independent legacy writers could own the source.
	if os.Getenv("QNEXT_SHARED_UPSTOX") != "1" || os.Getenv("QNEXT_DIRECT_CANONICAL_ONLY") == "1" {
		return true, time.Time{}, errors.New("canonical cutover requires shared ownership")
	}
	return parseDependencyCutover(value)
}

func environmentDependencyCutover() (bool, time.Time, error) {
	if os.Getenv("QNEXT_PERMANENT_DEPENDENCY_OMISSION") != "1" {
		return false, time.Time{}, nil
	}
	return parseDependencyCutover(os.Getenv("QNEXT_PERMANENT_DEPENDENCY_FROM_UTC"))
}

func parseDependencyCutover(value string) (bool, time.Time, error) {
	from, err := time.Parse("2006-01-02", value)
	if err != nil || from.Format("2006-01-02") != value {
		return true, time.Time{}, errors.New("invalid canonical dependency cutover date")
	}
	return true, from, nil
}
