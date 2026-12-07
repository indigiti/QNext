package marketcalendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync/atomic"
	"time"
)

// SessionRule is an append-only, date-effective policy for the shared NSE/BSE
// equity session. The first migration intentionally keeps both exchanges
// aligned; independently timed segments require instrument-aware routing.
type SessionRule struct {
	EffectiveFrom   string `json:"effective_from"`
	DerivativeClose int    `json:"derivative_close_minute"`
	Source          string `json:"source"`
}

type PolicyConfig struct {
	Version string        `json:"version"`
	Rules   []SessionRule `json:"rules"`
}

var activePolicy atomic.Pointer[PolicyConfig]

// ValidatePolicy rejects attempts to rewrite the built-in historical regimes.
// This first version changes only the 15:xx non-expiring derivative close.
func ValidatePolicy(config PolicyConfig) error {
	if config.Version == "" || len(config.Version) > 80 || len(config.Rules) == 0 || len(config.Rules) > 256 {
		return errors.New("session policy requires a version and 1 to 256 rules")
	}
	previous := "2026-12-07"
	for _, rule := range config.Rules {
		day, err := time.Parse("2006-01-02", rule.EffectiveFrom)
		if err != nil || day.Format("2006-01-02") != rule.EffectiveFrom || rule.EffectiveFrom <= previous {
			return fmt.Errorf("session policy dates must strictly increase after 2026-12-07: %q", rule.EffectiveFrom)
		}
		if rule.DerivativeClose < 30 || rule.DerivativeClose > 59 || rule.Source == "" || len(rule.Source) > 512 {
			return errors.New("session policy requires 15:30–15:59 derivative close and exchange notice reference")
		}
		previous = rule.EffectiveFrom
	}
	return nil
}

// InstallPolicy is called during process startup before consumers are started.
// It copies the validated rules into immutable memory. It deliberately does
// not expose runtime mutation: active-session hot reload needs a separate gate.
func InstallPolicy(config PolicyConfig) error {
	if err := ValidatePolicy(config); err != nil {
		return err
	}
	copied := config
	copied.Rules = append([]SessionRule(nil), config.Rules...)
	if !activePolicy.CompareAndSwap(nil, &copied) {
		return errors.New("session policy already installed")
	}
	return nil
}

func configuredDerivativeClose(config *PolicyConfig, day string) (int, bool) {
	if config == nil {
		return 0, false
	}
	index := sort.Search(len(config.Rules), func(i int) bool {
		return config.Rules[i].EffectiveFrom > day
	})
	if index == 0 {
		return 0, false
	}
	return config.Rules[index-1].DerivativeClose, true
}

// PolicyVersion reports the loaded configuration, not an unvalidated draft.
func PolicyVersion() string {
	if config := activePolicy.Load(); config != nil {
		return config.Version
	}
	return "builtin-dec07-2026"
}

// LoadOptionalPolicy loads a private runtime policy; a missing file keeps the
// certified built-in default. Invalid files fail startup rather than guessing.
func LoadOptionalPolicy(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 256*1024 {
		return errors.New("invalid session policy file")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 256*1024+1))
	decoder.DisallowUnknownFields()
	var config PolicyConfig
	if err := decoder.Decode(&config); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing session policy data")
	}
	return InstallPolicy(config)
}
