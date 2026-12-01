package feedstatus

import (
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/observability"
)

type ProviderSnapshot struct {
	Observed            uint64  `json:"observed"`
	LastEventTimeMS     int64   `json:"last_event_time_ms"`
	LastTradeTimeMS     int64   `json:"last_trade_time_ms,omitempty"`
	LastReceivedTimeMS  int64   `json:"last_received_time_ms"`
	LastProcessedTimeMS int64   `json:"last_processed_time_ms,omitempty"`
	LastPrice           float64 `json:"last_price,omitempty"`
}

type InstrumentSnapshot struct {
	Provider            string         `json:"provider"`
	Price               float64        `json:"price"`
	LastEventTimeMS     int64          `json:"last_event_time_ms"`
	LastTradeTimeMS     int64          `json:"last_trade_time_ms,omitempty"`
	LastReceivedTimeMS  int64          `json:"last_received_time_ms"`
	LastProcessedTimeMS int64          `json:"last_processed_time_ms,omitempty"`
	Quality             domain.Quality `json:"quality"`
	SyntheticVersion    string         `json:"synthetic_version,omitempty"`
}

type Snapshot struct {
	Providers     map[string]ProviderSnapshot   `json:"providers"`
	Instruments   map[string]InstrumentSnapshot `json:"instruments"`
	Synthetic     any                           `json:"synthetic,omitempty"`
	Synthetics    map[string]any                `json:"synthetics,omitempty"`
	VolumeProxies any                           `json:"volume_proxies,omitempty"`
	Runtime       observability.Snapshot        `json:"runtime"`
	SystemFlow    map[string]any                `json:"system_flow,omitempty"`
}

type Tracker struct {
	mu                sync.RWMutex
	providers         map[string]ProviderSnapshot
	instruments       map[string]InstrumentSnapshot
	syntheticStatus   func() any
	syntheticStatuses map[string]func() any
	volumeStatus      func() any
	flowSources       map[string]func() any
}

var (
	defaultTrackerMu sync.RWMutex
	defaultTracker   *Tracker
)

func New() *Tracker {
	tracker := &Tracker{
		providers:         map[string]ProviderSnapshot{},
		instruments:       map[string]InstrumentSnapshot{},
		syntheticStatuses: map[string]func() any{},
		flowSources:       map[string]func() any{},
	}
	defaultTrackerMu.Lock()
	defaultTracker = tracker
	defaultTrackerMu.Unlock()
	return tracker
}

func ObserveDefault(tick domain.Tick) {
	defaultTrackerMu.RLock()
	tracker := defaultTracker
	defaultTrackerMu.RUnlock()
	if tracker != nil {
		tracker.Observe(tick)
	}
}

func SetDefaultSyntheticStatusFor(instrumentID string, status func() any) {
	defaultTrackerMu.RLock()
	tracker := defaultTracker
	defaultTrackerMu.RUnlock()
	if tracker != nil {
		tracker.SetSyntheticStatusFor(instrumentID, status)
	}
}

func (t *Tracker) Observe(tick domain.Tick) {
	if t == nil || tick.InstrumentID == "" || tick.Provider == "" || tick.Price <= 0 || tick.EventTime.IsZero() {
		return
	}

	eventMS := tick.EventTime.UTC().UnixMilli()
	tradeMS := int64(0)
	if !tick.TradeTime.IsZero() {
		tradeMS = tick.TradeTime.UTC().UnixMilli()
	}
	received := tick.ReceivedTime.UTC()
	if received.IsZero() {
		received = tick.EventTime.UTC()
	}
	receivedMS := received.UnixMilli()
	processed := tick.ProcessedTime.UTC()
	if processed.IsZero() {
		processed = received
	}
	processedMS := processed.UnixMilli()

	t.mu.Lock()
	provider := t.providers[tick.Provider]
	provider.Observed++
	if eventMS >= provider.LastEventTimeMS {
		provider.LastEventTimeMS = eventMS
		provider.LastPrice = tick.Price
	}
	if tradeMS > provider.LastTradeTimeMS {
		provider.LastTradeTimeMS = tradeMS
	}
	if receivedMS > provider.LastReceivedTimeMS {
		provider.LastReceivedTimeMS = receivedMS
	}
	if processedMS > provider.LastProcessedTimeMS {
		provider.LastProcessedTimeMS = processedMS
	}
	t.providers[tick.Provider] = provider

	current := t.instruments[tick.InstrumentID]
	if eventMS >= current.LastEventTimeMS {
		t.instruments[tick.InstrumentID] = InstrumentSnapshot{
			Provider:            tick.Provider,
			Price:               tick.Price,
			LastEventTimeMS:     eventMS,
			LastTradeTimeMS:     tradeMS,
			LastReceivedTimeMS:  receivedMS,
			LastProcessedTimeMS: processedMS,
			Quality:             tick.Quality,
			SyntheticVersion:    tick.SyntheticVersion,
		}
	}
	t.mu.Unlock()
}

func (t *Tracker) SetSyntheticStatus(status func() any) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.syntheticStatus = status
	t.mu.Unlock()
}

func (t *Tracker) SetSyntheticStatusFor(instrumentID string, status func() any) {
	if t == nil || instrumentID == "" || status == nil {
		return
	}
	t.mu.Lock()
	t.syntheticStatuses[instrumentID] = status
	t.mu.Unlock()
}

func (t *Tracker) SetVolumeStatus(status func() any) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.volumeStatus = status
	t.mu.Unlock()
}

func (t *Tracker) SetFlowSource(name string, source func() any) {
	if t == nil || name == "" || source == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.flowSources == nil {
		t.flowSources = make(map[string]func() any)
	}
	t.flowSources[name] = source
}

func (t *Tracker) Snapshot() Snapshot {
	if t == nil {
		return Snapshot{
			Providers:   map[string]ProviderSnapshot{},
			Instruments: map[string]InstrumentSnapshot{},
			Runtime:     observability.Current(),
		}
	}

	t.mu.RLock()
	providers := make(map[string]ProviderSnapshot, len(t.providers))
	for key, value := range t.providers {
		providers[key] = value
	}
	instruments := make(map[string]InstrumentSnapshot, len(t.instruments))
	for key, value := range t.instruments {
		instruments[key] = value
	}
	status := t.syntheticStatus
	volumeStatus := t.volumeStatus
	statuses := make(map[string]func() any, len(t.syntheticStatuses))
	for key, value := range t.syntheticStatuses {
		statuses[key] = value
	}
	flows := make(map[string]func() any, len(t.flowSources))
	for name, source := range t.flowSources {
		flows[name] = source
	}
	t.mu.RUnlock()

	flow := make(map[string]any, len(flows))
	for name, source := range flows {
		flow[name] = source()
	}
	var synthetic any
	if status != nil {
		synthetic = status()
	}
	synthetics := make(map[string]any, len(statuses))
	for key, statusFn := range statuses {
		synthetics[key] = statusFn()
	}
	var volumeProxies any
	if volumeStatus != nil {
		volumeProxies = volumeStatus()
	}
	return Snapshot{
		Providers:     providers,
		Instruments:   instruments,
		Synthetic:     synthetic,
		Synthetics:    synthetics,
		VolumeProxies: volumeProxies,
		Runtime:       observability.Current(),
		SystemFlow:    flow,
	}
}

// MostRecentProcessedMS is a low-cost ingestion readiness signal.
func (t *Tracker) MostRecentProcessedMS(providers ...string) int64 {
	if t == nil {
		return 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	var latest int64
	if len(providers) > 0 {
		for _, name := range providers {
			if at := t.providers[name].LastProcessedTimeMS; at > latest {
				latest = at
			}
		}
		return latest
	}
	for _, provider := range t.providers {
		if provider.LastProcessedTimeMS > latest {
			latest = provider.LastProcessedTimeMS
		}
	}
	return latest
}

// InstrumentProcessedMS isolates readiness by canonical instrument, rather
// than allowing another active symbol on the same provider to mask a stale feed.
func (t *Tracker) InstrumentProcessedMS(instrumentID string) int64 {
	if t == nil {
		return 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.instruments[instrumentID].LastProcessedTimeMS
}

func AgeMS(atMS int64, now time.Time) int64 {
	if atMS <= 0 {
		return -1
	}
	age := now.UTC().UnixMilli() - atMS
	if age < 0 {
		return 0
	}
	return age
}
