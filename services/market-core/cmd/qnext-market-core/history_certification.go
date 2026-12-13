package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

type historyCertification struct {
	Parity         pipeline.HistoricalParity       `json:"report"`
	FullSourceDay  bool                            `json:"full_source_day"`
	RetireEligible bool                            `json:"retire_eligible"`
	ElapsedMS      int64                           `json:"elapsed_ms"`
	BarsSHA256     string                          `json:"bars_sha256"`
	CanonicalExact bool                            `json:"canonical_exact"`
	Dependencies   *history.CanonicalDependencyDay `json:"dependencies,omitempty"`
}

// 1s is never reconstructible from 5s. Eligibility here is exclusively
// for lossless archival with a verified backup/reference, not destruction.
func certifyOneSecondArchive(store *history.Store, id string, day time.Time) (historyCertification, error) {
	started := time.Now()
	var result historyCertification
	if !canonicalAuditID.MatchString(id) || strings.HasPrefix(id, "OKX:") {
		return result, errors.New("unsupported 1s archive instrument")
	}
	audit, err := auditCanonicalDay(store, id, day)
	if err != nil {
		return result, err
	}
	result.FullSourceDay = len(audit.Lanes) == 3
	for _, lane := range audit.Lanes {
		if !lane.Complete || lane.Degraded != 0 {
			result.FullSourceDay = false
		}
	}
	result.RetireEligible = result.FullSourceDay && len(audit.Pairs) == 2
	for _, pair := range audit.Pairs {
		if !pair.Checked || pair.Compared == 0 || pair.Mismatched != 0 {
			result.RetireEligible = false
		}
	}
	if result.RetireEligible {
		bars, err := store.LoadDay(id, "1s", day)
		if err != nil {
			return result, err
		}
		result.BarsSHA256, err = history.HistoryBarsDigest(bars)
		if err != nil {
			return result, err
		}
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	return result, nil
}

func certifyHistoryDay(store *history.Store, id, target string, day time.Time) (historyCertification, error) {
	if target == "1s" {
		return certifyOneSecondArchive(store, id, day)
	}
	started := time.Now()
	var result historyCertification
	sourceTF, supported := pipeline.HistoricalSourceTimeframe(target)
	if !supported || len(id) > 128 || !(strings.HasPrefix(id, "NSE:") ||
		strings.HasPrefix(id, "BSE:") || strings.HasPrefix(id, "QNEXT:")) {
		return result, errors.New("unsupported instrument or target")
	}
	source, err := store.LoadDay(id, sourceTF, day)
	if err != nil {
		return result, err
	}
	existing, err := store.LoadDay(id, target, day)
	if err != nil {
		return result, err
	}
	policy := candle.New("offline-history-certification")
	for _, bar := range source {
		policy.ObserveSourceExpiry(domain.Tick{InstrumentID: id, EventTime: bar.OpenTime, SourceExpiry: bar.SourceExpiry})
	}
	if len(source) > 0 {
		open, closeAt := policy.InstrumentSessionBounds(id, source[0].OpenTime)
		step, err := candle.ParseTimeframe(sourceTF)
		if err != nil {
			return result, err
		}
		result.FullSourceDay = step > 0 && closeAt.Sub(open)%step == 0 &&
			len(source) == int(closeAt.Sub(open)/step) &&
			open.UTC().Truncate(24*time.Hour).Equal(day)
		for i, bar := range source {
			if !bar.OpenTime.Equal(open.Add(time.Duration(i)*step)) ||
				!bar.CloseTime.Equal(bar.OpenTime.Add(step)) ||
				(bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered) ||
				(bar.VolumeSource != "" && bar.VolumeSource != "FUTURES_PROXY") {
				result.FullSourceDay = false
				break
			}
		}
	}
	result.Parity, err = pipeline.AuditHistoricalIntraday(id, target, source, existing, policy)
	if err != nil {
		return result, err
	}
	result.RetireEligible = result.FullSourceDay && result.Parity.Parity
	if result.RetireEligible {
		result.BarsSHA256, err = history.HistoryBarsDigest(existing)
		if err != nil {
			return result, err
		}
		derived, incomplete, reconstructErr := pipeline.ReconstructClosedIntraday(id, target, source, candle.New("offline-history-digest"))
		if reconstructErr == nil && incomplete == 0 {
			digest, digestErr := history.HistoryBarsDigest(derived)
			result.CanonicalExact = digestErr == nil && digest == result.BarsSHA256
		}
		// Optional recovery acceleration, never a replacement for the
		// independently verified archive or the existing retirement gate.
		// Keep the original 4 KiB reference contract for rollback builds.
		// Large manifests remain offline evidence, not retirement metadata.
		if len(existing) <= 16 {
			if proof, proofErr := store.BuildCanonicalDependencyDay(id, target, day, pipeline.HistoricalSourceTimeframe,
				pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); proofErr == nil {
				if recovered, replayErr := store.ResolveCanonicalDependencyDay(proof, pipeline.HistoricalSourceTimeframe,
					pipeline.ReconstructClosedIntraday); replayErr == nil {
					if digest, digestErr := history.HistoryBarsDigest(recovered); digestErr == nil && digest == result.BarsSHA256 {
						result.Dependencies = &proof
					}
				}
			}
		}
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	return result, nil
}

// This diagnostic exits before any runtime, feed, raw retention or HTTP setup.
func historyCertificationCLI(args []string, out io.Writer) error {
	if len(args) != 4 {
		return errors.New("usage: --certify-history-day STORAGE_ROOT INSTRUMENT_ID TIMEFRAME UTC_DAY")
	}
	root, id, target := args[0], args[1], args[2]
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		return errors.New("absolute storage root required")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return errors.New("storage root unavailable")
	}
	day, err := time.Parse("2006-01-02", args[3])
	if err != nil || !day.Before(time.Now().UTC().Truncate(24*time.Hour)) {
		return errors.New("closed UTC day required")
	}
	result, err := certifyHistoryDay(history.New(root), id, target, day)
	if err != nil {
		return fmt.Errorf("certify history: %w", err)
	}
	return json.NewEncoder(out).Encode(result)
}
