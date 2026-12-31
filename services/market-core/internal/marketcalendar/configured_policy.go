package marketcalendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// SessionRule is an append-only, date-effective policy for the shared NSE/BSE
// equity session. The first migration intentionally keeps both exchanges
// aligned; independently timed segments require instrument-aware routing.
type SessionRule struct {
	EffectiveFrom   string `json:"effective_from"`
	DerivativeClose int    `json:"derivative_close_minute"`
	ExpiryClose     int    `json:"index_expiry_close_minute,omitempty"`
	Source          string `json:"source"`
}

type PolicyConfig struct {
	Version       string         `json:"version"`
	Rules         []SessionRule  `json:"rules"`
	CalendarYears []CalendarYear `json:"calendar_years,omitempty"`
}

var activePolicy atomic.Pointer[PolicyConfig]

type policyFingerprintEntry struct {
	policy *PolicyConfig
	value  string
}

var policyFingerprintCache atomic.Pointer[policyFingerprintEntry]

// ValidatePolicy rejects attempts to rewrite the built-in historical regimes.
// This first version changes only the 15:xx non-expiring derivative close.
func ValidatePolicy(config PolicyConfig) error {
	if config.Version == "" || len(config.Version) > 80 || len(config.Rules) > 256 {
		return errors.New("session policy requires a version and at most 256 rules")
	}
	previous := "2026-12-07"
	for _, rule := range config.Rules {
		day, err := time.Parse("2006-01-02", rule.EffectiveFrom)
		if err != nil || day.Format("2006-01-02") != rule.EffectiveFrom || rule.EffectiveFrom <= previous {
			return fmt.Errorf("session policy dates must strictly increase after 2026-12-07: %q", rule.EffectiveFrom)
		}
		if rule.DerivativeClose < 30 || rule.DerivativeClose > 59 || strings.TrimSpace(rule.Source) == "" || len(rule.Source) > 512 {
			return errors.New("session policy requires 15:30–15:59 derivative close and exchange notice reference")
		}
		if rule.ExpiryClose != 0 && (rule.ExpiryClose < 30 || rule.ExpiryClose > rule.DerivativeClose) {
			return errors.New("index expiry close must be between 15:30 and derivative close")
		}
		previous = rule.EffectiveFrom
	}
	return validateCalendarYears(config.CalendarYears)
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
	copied.CalendarYears = copyCalendarYears(config.CalendarYears)
	if !activePolicy.CompareAndSwap(nil, &copied) {
		return errors.New("session policy already installed")
	}
	return nil
}

func configuredRule(config *PolicyConfig, day string) (SessionRule, bool) {
	if config == nil {
		return SessionRule{}, false
	}
	index := sort.Search(len(config.Rules), func(i int) bool {
		return config.Rules[i].EffectiveFrom > day
	})
	if index == 0 {
		return SessionRule{}, false
	}
	return config.Rules[index-1], true
}

func configuredDerivativeClose(config *PolicyConfig, day string) (int, bool) {
	rule, ok := configuredRule(config, day)
	return rule.DerivativeClose, ok
}

// PolicyVersion reports the loaded configuration, not an unvalidated draft.
func PolicyVersion() string {
	if config := activePolicy.Load(); config != nil {
		return config.Version
	}
	return "builtin-dec07-2026"
}

// PolicyFingerprint binds recovery evidence to the complete immutable
// calendar configuration rather than an operator-selected version label.
func PolicyFingerprint() string {
	config := activePolicy.Load()
	if cached := policyFingerprintCache.Load(); cached != nil && cached.policy == config {
		return cached.value
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	value := hex.EncodeToString(sum[:])
	policyFingerprintCache.Store(&policyFingerprintEntry{policy: config, value: value})
	return value
}

// LoadOptionalPolicy loads a private runtime policy; a missing file keeps the
// certified built-in default. Invalid files fail startup rather than guessing.
func LoadOptionalPolicy(path string) error {
	config, err := readPolicy(path)
	if errors.Is(err, os.ErrNotExist) {
		return InstallPolicy(Default2027Policy())
	}
	if err != nil {
		return err
	}
	return InstallPolicy(config)
}

func readPolicy(path string) (PolicyConfig, error) {
	file, err := os.Open(path)
	if err != nil {
		return PolicyConfig{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return PolicyConfig{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 256*1024 {
		return PolicyConfig{}, errors.New("invalid session policy file")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 256*1024+1))
	decoder.DisallowUnknownFields()
	var config PolicyConfig
	if err := decoder.Decode(&config); err != nil {
		return PolicyConfig{}, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return PolicyConfig{}, errors.New("unexpected trailing session policy data")
	}
	if config.Rules == nil {
		return PolicyConfig{}, errors.New("session policy requires explicit rules array")
	}
	// Normalize empty slices so an unchanged policy is a no-op on reload.
	if len(config.CalendarYears) == 0 {
		config.CalendarYears = nil
	}
	return config, ValidatePolicy(config)
}

// ValidatePolicyAppend accepts new future entries or removal of a future
// suffix only. A rollback cannot remove today's or any earlier rule/year.
// Retained entries are immutable even if their effective date is future.
func ValidatePolicyAppend(current *PolicyConfig, next PolicyConfig, now time.Time) error {
	if err := ValidatePolicy(next); err != nil {
		return err
	}
	day := now.In(equityIST).Format("2006-01-02")
	var rules []SessionRule
	var years []CalendarYear
	if current != nil {
		if next.Version == current.Version {
			return errors.New("session reload requires a new version")
		}
		rules = current.Rules
		years = current.CalendarYears
	}
	ruleCount := min(len(rules), len(next.Rules))
	for i := 0; i < ruleCount; i++ {
		if rules[i] != next.Rules[i] {
			return errors.New("session reload cannot rewrite installed rules")
		}
	}
	for _, rule := range rules[ruleCount:] {
		if rule.EffectiveFrom <= day {
			return errors.New("session rollback cannot remove an active or historical rule")
		}
	}
	for _, rule := range next.Rules[ruleCount:] {
		if rule.EffectiveFrom <= day {
			return errors.New("session reload rejected a non-future effective date")
		}
	}
	yearCount := min(len(years), len(next.CalendarYears))
	for i := 0; i < yearCount; i++ {
		if !reflect.DeepEqual(years[i], next.CalendarYears[i]) {
			return errors.New("session reload cannot rewrite installed calendar years")
		}
	}
	for _, year := range years[yearCount:] {
		if fmt.Sprintf("%04d-01-01", year.Year) <= day {
			return errors.New("session rollback cannot remove an active or historical calendar year")
		}
	}
	for _, year := range next.CalendarYears[yearCount:] {
		if fmt.Sprintf("%04d-01-01", year.Year) <= day {
			return errors.New("calendar reload rejected a year that has already started")
		}
	}
	return nil
}

// ReloadFuturePolicy performs no disk work on the tick path. Failed validation
// leaves the last approved immutable snapshot active.
func ReloadFuturePolicy(path string, now time.Time) error {
	config, err := readPolicy(path)
	current := activePolicy.Load()
	if errors.Is(err, os.ErrNotExist) && (current == nil || (current.Version == "exchange-2027-regular-v1" && len(current.Rules) == 0 && reflect.DeepEqual(current.CalendarYears, Default2027Policy().CalendarYears))) {
		return nil
	}
	if err != nil {
		return err
	}
	if current != nil && config.Version == current.Version && len(config.Rules) == len(current.Rules) && reflect.DeepEqual(config.CalendarYears, current.CalendarYears) {
		same := true
		for i, rule := range current.Rules {
			if config.Rules[i] != rule {
				same = false
				break
			}
		}
		if same {
			return nil
		}
	}
	if err := ValidatePolicyAppend(current, config, now); err != nil {
		return err
	}
	if !activePolicy.CompareAndSwap(current, &config) {
		return errors.New("session policy changed during reload")
	}
	return nil
}

// RunPolicyReload is context-bound and uses a single low-rate timer per
// runtime. It cannot change the effective rules of the current trading day.
func RunPolicyReload(ctx context.Context, path string, onError func(error)) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	lastError := ""
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			err := ReloadFuturePolicy(path, now)
			if err == nil {
				lastError = ""
				continue
			}
			if onError != nil && err.Error() != lastError {
				lastError = err.Error()
				onError(err)
			}
		}
	}
}
