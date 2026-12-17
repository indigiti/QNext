// Package directfeed defines the normalized direct-market adapter boundary.
// Synthetic/volume-proxy providers retain their specialized routing.
package directfeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

const MaxAdditionalFeeds = 8

type Spec struct {
	Adapter      string `json:"adapter"`
	InstrumentID string `json:"instrument_id"`
	ProviderKey  string `json:"provider_key"`
	Enabled      bool   `json:"enabled"`
	Record1s     bool   `json:"record_1s,omitempty"`
}

type Binding struct {
	Instrument symbol.Instrument
	Provider   string
	Key        string
	// Nil retains the existing 1m/5s repair contract.
	HistoryTimeframes []string
	EngineVersion     string
	History           func(context.Context, string, time.Time, time.Time) ([]domain.Bar, error)
	Run               func(context.Context, func(domain.Tick) error, func(context.Context) error) error
}

func (b Binding) SupportsHistory(tf string) bool {
	if b.HistoryTimeframes == nil {
		return tf == "1m" || tf == "5s"
	}
	for _, supported := range b.HistoryTimeframes {
		if tf == supported {
			return true
		}
	}
	return false
}

type Adapter func(context.Context, Spec) (Binding, error)

// Registry is populated at process startup, before any adapter is started.
type Registry struct {
	adapters map[string]Adapter
}

func NewRegistry() *Registry {
	return &Registry{adapters: make(map[string]Adapter)}
}

func (r *Registry) Register(name string, adapter Adapter) error {
	if !validAdapter.MatchString(name) || adapter == nil {
		return errors.New("invalid direct adapter")
	}
	if _, exists := r.adapters[name]; exists {
		return errors.New("direct adapter already registered")
	}
	r.adapters[name] = adapter
	return nil
}

var validAdapter = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var validID = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{0,31}:[A-Z0-9][A-Z0-9_-]{0,95}$`)

func (s Spec) Validate() error {
	if !validAdapter.MatchString(s.Adapter) || !validID.MatchString(s.InstrumentID) ||
		strings.TrimSpace(s.ProviderKey) != s.ProviderKey || len(s.ProviderKey) > 128 {
		return errors.New("invalid direct feed identity")
	}
	return nil
}

func Load(path string) ([]Spec, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("direct feed configuration must be a regular file")
	}
	// Limit input even when an operator accidentally supplies a large file.
	const maxBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBytes {
		return nil, errors.New("direct feed configuration too large")
	}
	var cfg struct {
		Feeds []struct {
			Spec
			Enabled  json.RawMessage `json:"enabled"`
			Record1s json.RawMessage `json:"record_1s"`
		} `json:"feeds"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("direct feed configuration must contain one JSON object")
	}
	if cfg.Feeds == nil || len(cfg.Feeds) > MaxAdditionalFeeds {
		return nil, errors.New("direct feed configuration missing feeds or exceeds limit")
	}
	seen := make(map[string]bool)
	seenProvider := make(map[string]bool)
	specs := make([]Spec, 0, len(cfg.Feeds))
	for _, entry := range cfg.Feeds {
		spec := entry.Spec
		// Omitted flags retain the legacy false default. Explicit null is
		// not a boolean and must not silently disable an existing lane.
		for _, raw := range []json.RawMessage{entry.Enabled, entry.Record1s} {
			if len(raw) != 0 && string(raw) != "true" && string(raw) != "false" {
				return nil, errors.New("direct feed recording flags must be boolean")
			}
		}
		spec.Enabled = string(entry.Enabled) == "true"
		spec.Record1s = string(entry.Record1s) == "true"
		if err := spec.Validate(); err != nil {
			return nil, err
		}
		if seen[spec.InstrumentID] {
			return nil, fmt.Errorf("duplicate direct instrument %s", spec.InstrumentID)
		}
		seen[spec.InstrumentID] = true
		if spec.Enabled && spec.ProviderKey != "" {
			key := spec.Adapter + "\x00" + spec.ProviderKey
			if seenProvider[key] {
				return nil, errors.New("duplicate enabled direct provider key")
			}
			seenProvider[key] = true
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

// Prepare performs discovery before atomically making the symbol visible.
// It never starts ingestion for disabled, unknown or unverified instruments.
func (r *Registry) Prepare(ctx context.Context, spec Spec, symbols *symbol.Registry, calendars *marketcalendar.Registry) (Binding, error) {
	if symbols == nil {
		return Binding{}, errors.New("direct feed requires symbol registry")
	}
	binding, err := r.Discover(ctx, spec, calendars)
	if err != nil {
		return Binding{}, err
	}
	if err := symbols.RegisterMapped(binding.Instrument, symbol.ProviderInstrument{
		Provider: binding.Provider, InstrumentID: binding.Instrument.ID, ProviderKey: binding.Key,
	}); err != nil {
		return Binding{}, err
	}
	return binding, nil
}

// Discover validates the adapter result without publishing a symbol. Startup
// can perform independent network discovery concurrently, then commit mappings
// in configuration order so provider-key collisions remain deterministic.
func (r *Registry) Discover(ctx context.Context, spec Spec, calendars *marketcalendar.Registry) (Binding, error) {
	if err := spec.Validate(); err != nil {
		return Binding{}, err
	}
	if !spec.Enabled {
		return Binding{}, errors.New("direct feed disabled")
	}
	adapter, ok := r.adapters[spec.Adapter]
	if !ok {
		return Binding{}, errors.New("unknown direct adapter")
	}
	if calendars == nil {
		return Binding{}, errors.New("direct feed requires calendar registry")
	}
	binding, err := adapter(ctx, spec)
	if err != nil {
		return Binding{}, err
	}
	if binding.Instrument.ID != spec.InstrumentID || binding.History == nil || binding.Run == nil ||
		binding.Provider == "" || binding.Key == "" ||
		(spec.ProviderKey != "" && spec.ProviderKey != binding.Key) ||
		binding.Instrument.Synthetic || binding.Instrument.DataMode != "stream" {
		return Binding{}, errors.New("adapter returned incompatible direct binding")
	}
	if binding.HistoryTimeframes != nil && !binding.SupportsHistory("1m") {
		return Binding{}, errors.New("direct binding requires minute history")
	}
	seenFrames := make(map[string]bool, len(binding.HistoryTimeframes))
	for _, tf := range binding.HistoryTimeframes {
		if seenFrames[tf] || (tf != "1m" && tf != "5s" && tf != "1s") {
			return Binding{}, errors.New("unsupported or duplicate direct history capability")
		}
		seenFrames[tf] = true
	}
	cal, ok := calendars.Definition(binding.Instrument.CalendarID)
	if !ok || cal.Timezone != binding.Instrument.Timezone {
		return Binding{}, errors.New("unregistered or incompatible direct calendar")
	}
	// This runtime lane supports continuous UTC sessions only. Reject an
	// unsupported calendar before exposing a symbol to the shared engine.
	if !cal.Continuous || cal.Timezone != "UTC" {
		return Binding{}, errors.New("direct calendar requires continuous UTC policy")
	}
	return binding, nil
}
