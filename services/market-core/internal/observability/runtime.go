package observability

import "sync"

type Snapshot struct {
	Capture      any               `json:"capture,omitempty"`
	Broker       any               `json:"broker,omitempty"`
	Demand       any               `json:"demand,omitempty"`
	History      any               `json:"history,omitempty"`
	QuotePricing any               `json:"quote_pricing,omitempty"`
	Subminute    any               `json:"subminute,omitempty"`
	HTTPBars     HTTPBarsStats     `json:"http_bars"`
	Process      *ProcessResources `json:"process,omitempty"`
}

var (
	mu                 sync.RWMutex
	captureSource      func() any
	brokerSource       func() any
	demandSource       func() any
	historySource      func() any
	quotePricingSource func() any
	subminuteSource    func() any
)

func SetCaptureSource(source func() any) {
	mu.Lock()
	captureSource = source
	mu.Unlock()
}

func SetBrokerSource(source func() any) {
	mu.Lock()
	brokerSource = source
	mu.Unlock()
}

func SetDemandSource(source func() any) {
	mu.Lock()
	demandSource = source
	mu.Unlock()
}

func SetHistorySource(source func() any) {
	mu.Lock()
	historySource = source
	mu.Unlock()
}

func SetQuotePricingSource(source func() any) {
	mu.Lock()
	quotePricingSource = source
	mu.Unlock()
}

func SetSubminuteSource(source func() any) {
	mu.Lock()
	subminuteSource = source
	mu.Unlock()
}

func Current() Snapshot {
	mu.RLock()
	capture := captureSource
	broker := brokerSource
	demand := demandSource
	history := historySource
	quotePricing := quotePricingSource
	subminute := subminuteSource
	mu.RUnlock()

	snapshot := Snapshot{HTTPBars: CurrentHTTPBars(), Process: currentProcessResources()}
	if capture != nil {
		snapshot.Capture = capture()
	}
	if broker != nil {
		snapshot.Broker = broker()
	}
	if demand != nil {
		snapshot.Demand = demand()
	}
	if history != nil {
		snapshot.History = history()
	}
	if quotePricing != nil {
		snapshot.QuotePricing = quotePricing()
	}
	if subminute != nil {
		snapshot.Subminute = subminute()
	}
	return snapshot
}

// CaptureStats reads only the diagnostic capture source, avoiding the much
// larger broker/history snapshots during periodic integrity sampling.
func CaptureStats() any {
	mu.RLock()
	source := captureSource
	mu.RUnlock()
	if source == nil {
		return nil
	}
	return source()
}
