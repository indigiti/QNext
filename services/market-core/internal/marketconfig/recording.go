package marketconfig

import (
	"errors"

	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// Only existing configured underlying/SYN identities and the supported NIFTY
// SYN+ identity can be excluded. Historical-only watchlist entries are not
// eligible for second-level formation. No new subscription is implied.
func (c Config) recordingIDs() map[string]bool {
	ids := make(map[string]bool)
	for _, market := range c.configuredMarkets() {
		ids[market.Underlying.InstrumentID] = true
		ids[market.Synthetic.InstrumentID] = true
		if market.Symbol == "NIFTY" {
			ids["QNEXT:NIFTY-SYN+"] = true
		}
	}
	return ids
}

func (c Config) validateOneSecondDisabled() error {
	ids := c.recordingIDs()
	for _, id := range c.OneSecondDisabled {
		if id == "" || !ids[id] {
			return errors.New("one_second_disabled contains an unknown or duplicate live instrument")
		}
		delete(ids, id)
	}
	return nil
}

// OneSecondSelection applies to the ordinary shared Indian pipeline. A nil
// result means legacy behavior (all instruments if the global lane is enabled).
func (c Config) OneSecondSelection() map[string]bool {
	if len(c.OneSecondDisabled) == 0 {
		return nil
	}
	ids := make(map[string]bool)
	for _, tf := range c.Timeframes {
		if tf == "1s" {
			ids = c.recordingIDs()
			break
		}
	}
	for _, id := range c.OneSecondDisabled {
		delete(ids, id)
	}
	return ids
}

// RecordingTimeframes filters a single SYN+ formation or shadow path without
// altering its chart/recovery policy, price calculation or canonical lanes.
func (c Config) RecordingTimeframes(id string, frames []string) []string {
	for _, disabled := range c.OneSecondDisabled {
		if disabled == id {
			out := make([]string, 0, len(frames))
			for _, tf := range frames {
				if tf != "1s" {
					out = append(out, tf)
				}
			}
			return out
		}
	}
	return append([]string(nil), frames...)
}

// WithCanonicalRecordingProfile explicitly adds all canonical recording
// lanes without changing the chart selection or per-instrument 1s exclusions.
// Historical-only watchlist instruments still use their separate minute path.
// WithStorageRecordingProfile binds both live writers to the same startup
// retention policy. Preserve explicit 1s exclusions and historical-only lanes.
// The permanent marker does not authorize derived write omission.
func (c Config) WithStorageRecordingProfile(storageRoot string, requested bool) (Config, error) {
	if requested || retention.PermanentMarketHistory(storageRoot) {
		return c.WithCanonicalRecordingProfile()
	}
	return c, nil
}

func (c Config) WithCanonicalRecordingProfile() (Config, error) {
	// Freeze the effective chart selection before adding hidden source lanes.
	if len(c.ChartTimeframes) == 0 {
		c.ChartTimeframes = c.EffectiveChartTimeframes()
	}
	frames := make([]string, 0, len(c.Timeframes)+3)
	frames = append(frames, c.Timeframes...)
	for _, required := range []string{"1s", "5s", "1m"} {
		found := false
		for _, tf := range frames {
			if tf == required {
				found = true
				break
			}
		}
		if !found {
			frames = append(frames, required)
		}
	}
	c.Timeframes = frames
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}
