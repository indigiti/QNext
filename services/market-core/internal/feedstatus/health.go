package feedstatus

import (
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

const (
	defaultCarryInstrumentFreshness = 30 * time.Second
	defaultCarryProviderFreshness   = 8 * time.Second
)

// HealthyForCarryDefault checks the active process tracker. It is used by the
// live runtime so a quiet index may carry briefly while the provider itself is
// demonstrably alive, without treating a connected-but-dead feed as healthy.
func HealthyForCarryDefault(instrumentID string, _ domain.Tick, now time.Time) bool {
	defaultTrackerMu.RLock()
	tracker := defaultTracker
	defaultTrackerMu.RUnlock()
	return tracker != nil && tracker.HealthyForCarry(instrumentID, now)
}

// HealthyForCarry returns true only when an instrument is still recent and
// its provider is actively delivering data. It is deliberately stricter than
// ordinary status reporting because a false positive here would fabricate a
// flat 5s candle across a genuine feed outage.
func (t *Tracker) HealthyForCarry(instrumentID string, now time.Time) bool {
	if t == nil || instrumentID == "" || now.IsZero() {
		return false
	}
	t.mu.RLock()
	instrument, ok := t.instruments[instrumentID]
	if !ok {
		t.mu.RUnlock()
		return false
	}
	provider, providerOK := t.providers[instrument.Provider]
	t.mu.RUnlock()
	if !providerOK || instrument.Price <= 0 || instrument.LastEventTimeMS <= 0 ||
		instrument.LastEventTimeMS > now.UnixMilli() || instrument.LastReceivedTimeMS > now.UnixMilli() ||
		provider.LastReceivedTimeMS > now.UnixMilli() {
		return false
	}
	if instrument.Quality == domain.QualityInvalid ||
		instrument.Quality == domain.QualityDegraded ||
		instrument.Quality == domain.QualityStale {
		return false
	}
	instrumentAge := AgeMS(instrument.LastReceivedTimeMS, now)
	eventAge := AgeMS(instrument.LastEventTimeMS, now)
	providerAge := AgeMS(provider.LastReceivedTimeMS, now)
	return eventAge >= 0 && eventAge <= defaultCarryInstrumentFreshness.Milliseconds() &&
		instrumentAge >= 0 &&
		instrumentAge <= defaultCarryInstrumentFreshness.Milliseconds() &&
		providerAge >= 0 &&
		providerAge <= defaultCarryProviderFreshness.Milliseconds()
}
