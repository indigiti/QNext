package pipeline

import (
	"errors"
	"math"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// HistoricalSourceTimeframe deliberately excludes canonical and calendar bars.
// Calendar buckets need separate exchange-calendar and provider parity gates.
func HistoricalSourceTimeframe(target string) (string, bool) {
	switch target {
	case "10s", "15s", "30s", "45s":
		return "5s", true
	case "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h":
		return "1m", true
	default:
		return "", false
	}
}

type HistoricalParity struct {
	SourceTimeframe   string `json:"source_timeframe"`
	TargetTimeframe   string `json:"target_timeframe"`
	SourceBars        int    `json:"source_bars"`
	ExistingBars      int    `json:"existing_bars"`
	ReconstructedBars int    `json:"reconstructed_bars"`
	MatchedBars       int    `json:"matched_bars"`
	MissingSource     int    `json:"missing_source"`
	MissingExisting   int    `json:"missing_existing"`
	MismatchedBars    int    `json:"mismatched_bars"`
	IncompleteBuckets int    `json:"incomplete_buckets"`
	Parity            bool   `json:"parity"`
}

// ReconstructClosedIntraday is a read-only, bounded day reconstruction using
// the same aggregation functions as the live pipeline. Callers must provide
// ordered, revision-deduplicated finalized source bars for a single UTC day.
// Missing children never become fabricated final bars. Existing data remains
// authoritative; the result is not a deletion authorization.
func ReconstructClosedIntraday(instrumentID, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
	sourceTF, ok := HistoricalSourceTimeframe(target)
	if !ok || policy == nil || instrumentID == "" || len(source) > 17280 {
		return nil, 0, errors.New("unsupported or unbounded historical reconstruction")
	}
	step, err := candle.ParseTimeframe(sourceTF)
	if err != nil {
		return nil, 0, err
	}
	if len(source) == 0 {
		return nil, 0, nil
	}
	day := source[0].OpenTime.UTC().Truncate(24 * time.Hour)
	dayEnd := day.Add(24 * time.Hour)
	// Source expiry evidence is required for the same session policy used
	// in live synthetic formation. Use a fresh engine per audit.
	for _, bar := range source {
		if bar.InstrumentID != instrumentID || bar.Timeframe != sourceTF || !bar.Final ||
			bar.OpenTime.IsZero() || bar.OpenTime.Before(day) || !bar.OpenTime.Before(dayEnd) ||
			!ValidHistoricalPrices(bar) {
			return nil, 0, errors.New("invalid canonical source bar")
		}
		policy.ObserveSourceExpiry(domain.Tick{InstrumentID: instrumentID, EventTime: bar.OpenTime, SourceExpiry: bar.SourceExpiry})
	}
	var result []domain.Bar
	incomplete := 0
	var group []domain.Bar
	var open, closeAt time.Time
	// The group maps are private to this reconstruction. Reuse their
	// storage across complete buckets; returned bars contain only values.
	var seconds subminuteState
	var minutes rollupState
	flush := func() {
		if len(group) == 0 {
			return
		}
		expected := int(closeAt.Sub(open) / step)
		complete := expected > 0 && closeAt.Sub(open)%step == 0 && len(group) == expected
		for i, bar := range group {
			if !bar.OpenTime.Equal(open.Add(time.Duration(i)*step)) ||
				!bar.CloseTime.Equal(bar.OpenTime.Add(step)) ||
				bar.AuthorityProvider != group[0].AuthorityProvider ||
				bar.SyntheticVersion != group[0].SyntheticVersion ||
				bar.SourceExpiry != group[0].SourceExpiry {
				complete = false
			}
		}
		knownVolume := ""
		for _, child := range group {
			if child.VolumeSource == "" {
				continue
			}
			if knownVolume != "" && child.VolumeSource != knownVolume {
				complete = false
			}
			knownVolume = child.VolumeSource
		}
		if !complete {
			incomplete++
			return
		}
		var derived domain.Bar
		if sourceTF == "5s" {
			children := seconds.children
			if children == nil {
				children = make(map[int64]domain.Bar, expected)
			}
			clear(children)
			seconds = subminuteState{open: open, close: closeAt, expected: expected, children: children, finals: expected}
			for _, bar := range group {
				seconds.children[bar.OpenTime.UnixMilli()] = bar
			}
			derived = aggregateSubminute(&seconds, target)
		} else {
			children := minutes.minutes
			if children == nil {
				children = make(map[int64]domain.Bar, expected)
			}
			clear(children)
			minutes = rollupState{open: open, close: closeAt,
				expected: expectedMinuteCount(open, closeAt, target, instrumentID, policy), minutes: children}
			for _, bar := range group {
				minutes.applyMinute(bar)
			}
			derived = aggregateRollup(&minutes, target, "candle-rollup-v2-incremental")
		}
		// A direct REST source may carry an explicit observed volume unit.
		// Preserve that label only when every child agrees. Never infer a
		// unit from a blank live-source field or mix distinct known units.
		volumeSource, volumeStatus := group[0].VolumeSource, group[0].VolumeStatus
		if volumeSource != "" && volumeSource != "FUTURES_PROXY" {
			for _, child := range group[1:] {
				if child.VolumeSource != volumeSource || child.VolumeStatus != volumeStatus {
					volumeSource = ""
					break
				}
			}
			if volumeSource != "" {
				derived.VolumeSource, derived.VolumeStatus = volumeSource, volumeStatus
			}
		}
		derived.Final = true
		result = append(result, derived)
	}
	for i, bar := range source {
		if i > 0 && !bar.OpenTime.After(source[i-1].OpenTime) {
			return nil, 0, errors.New("source bars must be strictly ordered and deduplicated")
		}
		childOpen, childClose, err := policy.BucketForInstrument(instrumentID, bar.OpenTime, sourceTF)
		if err != nil || !childOpen.Equal(bar.OpenTime) || !childClose.Equal(bar.CloseTime) {
			return nil, 0, errors.New("canonical source session boundary mismatch")
		}
		bucketOpen, bucketClose, err := policy.BucketForInstrument(instrumentID, bar.OpenTime, target)
		if err != nil {
			return nil, 0, err
		}
		if !bucketOpen.Equal(open) {
			flush()
			group = group[:0]
			open, closeAt = bucketOpen, bucketClose
		}
		group = append(group, bar)
	}
	flush()
	return result, incomplete, nil
}

// ValidHistoricalPrices checks finite, positive OHLC and nonnegative volume.
func ValidHistoricalPrices(bar domain.Bar) bool {
	for _, value := range []float64{bar.Open, bar.High, bar.Low, bar.Close, bar.Volume} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return bar.Open > 0 && bar.Close > 0 && bar.Low > 0 && bar.Volume >= 0 &&
		bar.High >= bar.Open && bar.High >= bar.Close && bar.Low <= bar.Open && bar.Low <= bar.Close
}

// HistoricalBarsEquivalent applies the exact price, volume and lineage
// contract used by the parity audit to a single finalized candle.
func HistoricalBarsEquivalent(a, b domain.Bar) bool {
	return historicalBarEqual(a, b)
}

func historicalBarEqual(a, b domain.Bar) bool {
	return a.InstrumentID == b.InstrumentID && a.Timeframe == b.Timeframe &&
		a.OpenTime.Equal(b.OpenTime) && a.CloseTime.Equal(b.CloseTime) &&
		a.Open == b.Open && a.High == b.High && a.Low == b.Low && a.Close == b.Close &&
		a.Volume == b.Volume && a.VolumeSource == b.VolumeSource && a.VolumeStatus == b.VolumeStatus &&
		a.Final && b.Final && a.Quality == b.Quality && a.Recovered == b.Recovered &&
		a.CarryForward == b.CarryForward && a.AuthorityProvider == b.AuthorityProvider &&
		a.SyntheticVersion == b.SyntheticVersion && a.SourceExpiry == b.SourceExpiry &&
		a.Revision == b.Revision && a.Corrected == b.Corrected &&
		a.CandleEngineVersion == b.CandleEngineVersion && a.SourceSequence == b.SourceSequence
}

// AuditHistoricalIntraday compares existing finalized history against complete
// canonical rollups. Both sides must match in both directions; empty or
// incomplete input is never certified.
func AuditHistoricalIntraday(instrumentID, target string, source, existing []domain.Bar, policy *candle.Engine) (HistoricalParity, error) {
	sourceTF, _ := HistoricalSourceTimeframe(target)
	report := HistoricalParity{SourceTimeframe: sourceTF, TargetTimeframe: target, SourceBars: len(source), ExistingBars: len(existing)}
	if len(existing) > 17280 {
		return report, errors.New("existing history exceeds day audit bound")
	}
	reconstructed, incomplete, err := ReconstructClosedIntraday(instrumentID, target, source, policy)
	if err != nil {
		return report, err
	}
	report.ReconstructedBars = len(reconstructed)
	report.IncompleteBuckets = incomplete
	expected := make(map[int64]domain.Bar, len(reconstructed))
	for _, bar := range reconstructed {
		expected[bar.OpenTime.UnixMilli()] = bar
	}
	for i, bar := range existing {
		if bar.InstrumentID != instrumentID || bar.Timeframe != target || !bar.Final ||
			!ValidHistoricalPrices(bar) || (i > 0 && !bar.OpenTime.After(existing[i-1].OpenTime)) {
			return report, errors.New("invalid existing history")
		}
		key := bar.OpenTime.UnixMilli()
		derived, ok := expected[key]
		if !ok {
			report.MissingSource++
			continue
		}
		delete(expected, key)
		if historicalBarEqual(bar, derived) {
			report.MatchedBars++
		} else {
			report.MismatchedBars++
		}
	}
	report.MissingExisting = len(expected)
	report.Parity = report.MatchedBars > 0 && report.MissingSource == 0 &&
		report.MissingExisting == 0 && report.MismatchedBars == 0 && report.IncompleteBuckets == 0
	return report, nil
}
