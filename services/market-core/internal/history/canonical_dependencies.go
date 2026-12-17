package history

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// CanonicalDependencyDay is a compact, versioned reconstruction contract.
// It contains no duplicate OHLCV data. Every bucket references the exact
// source revisions and hashes of normalized source and target bars.
// Original canonical revisions must remain available for its entire lifetime.
type CanonicalDependencyDay struct {
	Schema     string                `json:"schema"`
	Instrument string                `json:"instrument"`
	Day        string                `json:"day"`
	Source     string                `json:"source"`
	Target     string                `json:"target"`
	Calendar   string                `json:"calendar"`
	Buckets    []CanonicalDependency `json:"buckets"`
}

type CanonicalDependency struct {
	OpenMS      int64    `json:"open_ms"`
	CloseMS     int64    `json:"close_ms"`
	Revisions   []uint32 `json:"revisions"`
	SourceHash  string   `json:"source_hash"`
	TargetHash  string   `json:"target_hash"`
	CreatedMS   int64    `json:"created_ms,omitempty"`
	CorrectedMS int64    `json:"corrected_ms,omitempty"`
}

const dependencySchema = "QNEXT.CANONICAL.DEPENDENCY/1"

// BuildCanonicalDependencyDay is an offline, read-only certification step.
// A caller must stop writers/maintenance or use a consistent storage copy.
// It does not authorize omission or deletion of the existing target.
func (s *Store) BuildCanonicalDependencyDay(id, target string, day time.Time, resolve HistoricalSourceResolver,
	reconstruct HistoricalReconstructor, equal func(domain.Bar, domain.Bar) bool) (CanonicalDependencyDay, error) {
	var out CanonicalDependencyDay
	if s == nil || resolve == nil || reconstruct == nil || equal == nil || id == "" ||
		!day.Equal(day.UTC().Truncate(24*time.Hour)) || !day.Before(time.Now().UTC().Truncate(24*time.Hour)) {
		return out, errors.New("dependency certification requires a closed UTC day and parity contract")
	}
	sourceTF, supported := resolve(target)
	if !supported || (sourceTF != "5s" && sourceTF != "1m") || sourceTF == target {
		return out, errors.New("unsupported canonical dependency")
	}
	step, err := candle.ParseTimeframe(sourceTF)
	if err != nil {
		return out, err
	}
	unlock, err := retention.LockClosed(s.root, day, time.Now())
	if err != nil {
		return out, err
	}
	defer unlock()
	sourcePath, targetPath := s.dayPath(id, sourceTF, day), s.dayPath(id, target, day)
	sourceInfo, sourceOK := derivedSourceFiles(sourcePath)
	targetInfo, targetOK := derivedSourceFiles(targetPath)
	if !sourceOK || !targetOK {
		return out, errors.New("dependency certification requires physical bounded source and target")
	}
	budget := int64(derivedMaxSourceBytes)
	source, err := s.loadDayDisk(id, sourceTF, day, &budget)
	if err != nil {
		return out, err
	}
	budget = derivedMaxSourceBytes
	targets, err := s.loadDayDisk(id, target, day, &budget)
	if err != nil {
		return out, err
	}
	if len(source) == 0 || len(source) > 17280 || len(targets) == 0 || len(targets) > 17280 {
		return out, errors.New("dependency day is empty or exceeds its bound")
	}
	calendar := marketcalendar.PolicyFingerprint()
	out = CanonicalDependencyDay{Schema: dependencySchema, Instrument: id, Day: day.Format("2006-01-02"),
		Source: sourceTF, Target: target, Calendar: calendar}
	for _, original := range targets {
		if domain.ClassifyCandleStorage(original) != domain.StorageDerivedCandidate ||
			original.InstrumentID != id || original.Timeframe != target {
			return CanonicalDependencyDay{}, errors.New("protected or unsupported target requires physical history")
		}
		begin := sort.Search(len(source), func(i int) bool { return !source[i].OpenTime.Before(original.OpenTime) })
		end := sort.Search(len(source), func(i int) bool { return !source[i].OpenTime.Before(original.CloseTime) })
		children := source[begin:end]
		if err := validateDependencyChildren(id, sourceTF, original.OpenTime, original.CloseTime, step, children); err != nil {
			return CanonicalDependencyDay{}, err
		}
		policy := candle.New("canonical-dependency")
		bars, incomplete, err := reconstruct(id, target, children, policy)
		if err != nil || incomplete != 0 || len(bars) != 1 || !equal(original, bars[0]) {
			return CanonicalDependencyDay{}, errors.New("target dependency parity failed")
		}
		bars[0].CreatedAt, bars[0].CorrectedAt = original.CreatedAt, original.CorrectedAt
		want, err := HistoryBarsDigest([]domain.Bar{original})
		if err != nil {
			return CanonicalDependencyDay{}, err
		}
		got, err := HistoryBarsDigest(bars)
		if err != nil || got != want {
			return CanonicalDependencyDay{}, errors.New("target normalized dependency parity failed")
		}
		hash, err := HistoryBarsDigest(children)
		if err != nil {
			return CanonicalDependencyDay{}, err
		}
		revisions := make([]uint32, len(children))
		for i, child := range children {
			revisions[i] = child.Revision
		}
		out.Buckets = append(out.Buckets, CanonicalDependency{OpenMS: original.OpenTime.UnixMilli(),
			CloseMS: original.CloseTime.UnixMilli(), Revisions: revisions, SourceHash: hash, TargetHash: want,
			CreatedMS: unixMilliOrZero(original.CreatedAt), CorrectedMS: unixMilliOrZero(original.CorrectedAt)})
	}
	afterSource, ok1 := derivedSourceFiles(sourcePath)
	afterTarget, ok2 := derivedSourceFiles(targetPath)
	if !ok1 || !ok2 || !sourceInfo.equal(afterSource) || !targetInfo.equal(afterTarget) ||
		calendar != marketcalendar.PolicyFingerprint() {
		return CanonicalDependencyDay{}, errors.New("dependency evidence changed during certification")
	}
	return out, nil
}

func validateDependencyChildren(id, tf string, open, closeAt time.Time, step time.Duration, children []domain.Bar, allowObservedVolume ...bool) error {
	width := closeAt.Sub(open)
	if width <= 0 || width%step != 0 || len(children) != int(width/step) || len(children) == 0 || len(children) > 256 {
		return errors.New("incomplete canonical dependency bucket")
	}
	for i, bar := range children {
		if bar.InstrumentID != id || bar.Timeframe != tf || !bar.Final ||
			!bar.OpenTime.Equal(open.Add(time.Duration(i)*step)) || !bar.CloseTime.Equal(bar.OpenTime.Add(step)) ||
			(bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered) ||
			(bar.VolumeSource != "" && bar.VolumeSource != "FUTURES_PROXY" && !(len(allowObservedVolume) > 0 && allowObservedVolume[0])) {
			return errors.New("invalid canonical dependency child")
		}
	}
	return nil
}

// ResolveCanonicalDependencyDay reads historical source revisions, not just
// the latest revision. A later correction cannot silently alter the original
// target. Missing/ambiguous revisions, changed calendar or digest mismatch
// fail closed. No target file, live cache, or raw tick replay is required.
func (s *Store) ResolveCanonicalDependencyDay(proof CanonicalDependencyDay, resolve HistoricalSourceResolver,
	reconstruct HistoricalReconstructor) ([]domain.Bar, error) {
	return s.resolveCanonicalDependencyDay(proof, resolve, reconstruct, true)
}

// Existing retired-day readers already hold the retention lock.
func (s *Store) resolveCanonicalDependencyDay(proof CanonicalDependencyDay, resolve HistoricalSourceResolver,
	reconstruct HistoricalReconstructor, acquireRetention bool) ([]domain.Bar, error) {
	day, err := time.Parse("2006-01-02", proof.Day)
	live := proof.Schema == liveDependencySchema
	if live {
		resolve, reconstruct = liveDependencySource, reconstructLiveDependency
	}
	if s == nil || err != nil || resolve == nil || reconstruct == nil || (!live && proof.Schema != dependencySchema) ||
		proof.Instrument == "" || (!live && proof.Calendar != marketcalendar.PolicyFingerprint()) ||
		len(proof.Buckets) == 0 || len(proof.Buckets) > 17280 {
		return nil, errors.New("invalid canonical dependency manifest")
	}
	tf, ok := resolve(proof.Target)
	if !ok || tf != proof.Source || (tf != "5s" && tf != "1m") {
		return nil, errors.New("invalid canonical dependency lane")
	}
	step, err := candle.ParseTimeframe(tf)
	if err != nil {
		return nil, err
	}
	wanted := make(map[int64]uint32)
	var priorClose int64
	for _, b := range proof.Buckets {
		open, closeAt := time.UnixMilli(b.OpenMS), time.UnixMilli(b.CloseMS)
		width := closeAt.Sub(open)
		if b.OpenMS < priorClose || open.Before(day) || closeAt.After(day.Add(24*time.Hour)) ||
			width <= 0 || width%step != 0 || len(b.Revisions) != int(width/step) ||
			len(b.Revisions) > 256 || !validHistoryDigest(b.SourceHash) || !validHistoryDigest(b.TargetHash) {
			return nil, errors.New("invalid canonical dependency bucket")
		}
		for i, rev := range b.Revisions {
			wanted[b.OpenMS+int64(i)*step.Milliseconds()] = rev
		}
		priorClose = b.CloseMS
	}
	if len(wanted) > 17280 {
		return nil, errors.New("canonical dependency exceeds source bound")
	}
	if acquireRetention {
		unlock, err := retention.LockClosed(s.root, day, time.Now())
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	path := s.dayPath(proof.Instrument, tf, day)
	before, ok := derivedSourceFiles(path)
	if !ok {
		return nil, errors.New("canonical dependency source unavailable")
	}
	found, err := s.readDependencyRevisions(path, proof.Instrument, tf, wanted, live)
	if err != nil {
		return nil, err
	}
	var result []domain.Bar
	for _, b := range proof.Buckets {
		children := make([]domain.Bar, len(b.Revisions))
		for i := range children {
			child, ok := found[b.OpenMS+int64(i)*step.Milliseconds()]
			if !ok {
				return nil, errors.New("historical canonical dependency revision missing")
			}
			children[i] = child
		}
		if err := validateDependencyChildren(proof.Instrument, tf, time.UnixMilli(b.OpenMS), time.UnixMilli(b.CloseMS), step, children, live); err != nil {
			return nil, err
		}
		digest, err := HistoryBarsDigest(children)
		if live {
			digest, err = liveSourceDigest(children)
		}
		if err != nil || digest != b.SourceHash {
			return nil, errors.New("canonical dependency source checksum mismatch")
		}
		bars, incomplete, err := reconstruct(proof.Instrument, proof.Target, children, candle.New("canonical-dependency"))
		if err != nil || incomplete != 0 || len(bars) != 1 {
			return nil, errors.New("canonical dependency reconstruction failed")
		}
		bars[0].CreatedAt, bars[0].CorrectedAt = timeFromMilli(b.CreatedMS), timeFromMilli(b.CorrectedMS)
		digest, err = HistoryBarsDigest(bars)
		if err != nil || digest != b.TargetHash {
			return nil, errors.New("canonical dependency target checksum mismatch")
		}
		result = append(result, bars[0])
	}
	after, ok := derivedSourceFiles(path)
	if !ok || !before.equal(after) || (!live && proof.Calendar != marketcalendar.PolicyFingerprint()) {
		return nil, errors.New("canonical dependency changed during recovery")
	}
	return result, nil
}

func (s *Store) readDependencyRevisions(path, id, tf string, wanted map[int64]uint32, live bool) (map[int64]domain.Bar, error) {
	lock := s.diskLock(path)
	lock.Lock()
	defer lock.Unlock()
	return s.readDependencyRevisionsLocked(path, id, tf, wanted, live)
}

// Caller holds the source stripe for both verification and the subsequent
// append; older compact dependencies must survive repairs and flag rollback.
func (s *Store) readDependencyRevisionsLocked(path, id, tf string, wanted map[int64]uint32, live bool) (map[int64]domain.Bar, error) {
	keys := make(map[dependencyRevisionKey]struct{}, len(wanted))
	for at, rev := range wanted {
		keys[dependencyRevisionKey{at, rev}] = struct{}{}
	}
	matches, err := s.readDependencyRevisionSetLocked(path, id, tf, keys, live)
	if err != nil {
		return nil, err
	}
	found := make(map[int64]domain.Bar, len(matches))
	for key, bar := range matches {
		found[key.at] = bar
	}
	return found, nil
}

type dependencyRevisionKey struct {
	at  int64
	rev uint32
}

// Read every requested revision in one bounded scan, including several
// revisions of the same timestamp. Never weaken exact-payload validation.
func (s *Store) readDependencyRevisionSetLocked(path, id, tf string, wanted map[dependencyRevisionKey]struct{}, live bool) (map[dependencyRevisionKey]domain.Bar, error) {
	found := make(map[dependencyRevisionKey]domain.Bar, len(wanted))
	budget := int64(derivedMaxSourceBytes)
	for _, compressed := range []bool{true, false} {
		name := path
		if compressed {
			name += ".gz"
		}
		f, err := os.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		err = func() error {
			defer f.Close()
			var reader io.Reader = f
			if compressed {
				z, err := gzip.NewReader(f)
				if err != nil {
					return err
				}
				defer z.Close()
				reader = z
			} else if err := lockHistoryFile(f, false); err != nil {
				return err
			}
			limited := &io.LimitedReader{R: reader, N: budget + 1}
			scanner := bufio.NewScanner(limited)
			scanner.Buffer(make([]byte, 64*1024), 1024*1024)
			for scanner.Scan() {
				if limited.N == 0 {
					return errors.New("dependency scan exceeds byte budget")
				}
				var record barRecord
				if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
					return err
				}
				if (record.Schema != barRecordSchema && record.Schema != barRecordSchemaV1) ||
					record.InstrumentID != id || record.Timeframe != tf || !record.Final {
					return errors.New("invalid dependency source record")
				}
				key := dependencyRevisionKey{record.OpenTimeMS, record.Revision}
				if _, ok := wanted[key]; !ok {
					continue
				}
				bar := record.toBar()
				if prior, exists := found[key]; exists && prior != bar {
					// Idempotent retries may differ only in persistence timestamps.
					// Live proofs bind the semantic payload, not those timestamps.
					if !live || liveSourceBar(prior) != liveSourceBar(bar) {
						return fmt.Errorf("ambiguous canonical revision at %d", record.OpenTimeMS)
					}
				}
				found[key] = bar
			}
			if err := scanner.Err(); err != nil {
				return err
			}
			if limited.N == 0 {
				return errors.New("dependency scan exceeds byte budget")
			}
			budget = limited.N - 1
			return nil
		}()
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

// protectExistingDependencySourceLocked checks historical or unscoped source
// writes, including after omission has been disabled. Current scoped writes
// already use the serialized proof-lane contract. Keep exact older source
// revisions reconstructible; a correction must use a higher revision.
func (s *Store) protectExistingDependencySourceLocked(path string, bars []domain.Bar) error {
	first := bars[0]
	// A restored storage copy can contain references even if its permanent
	// history marker is absent. Existing proofs, not the current activation
	// policy, determine whether a source revision must remain immutable.
	if (first.Timeframe != "5s" && first.Timeframe != "1m") || s.omissionScoped(first) {
		return nil
	}
	targets := []string{"10s", "15s", "30s", "45s"}
	if first.Timeframe == "1m" {
		targets = []string{"2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h"}
	}
	protected := false
	for _, target := range targets {
		ref := s.dayPath(first.InstrumentID, target, first.OpenTime) + ".ref"
		if _, err := os.Lstat(ref); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		protected = true
		break
	}
	if !protected {
		return nil
	}
	// Validate all revisions in one bounded scan under the source lock.
	wanted := make(map[dependencyRevisionKey]struct{}, len(bars))
	payloads := make(map[dependencyRevisionKey]domain.Bar, len(bars))
	for _, bar := range bars {
		if bar.InstrumentID != first.InstrumentID || bar.Timeframe != first.Timeframe {
			return errors.New("canonical source repair identity mismatch")
		}
		key := dependencyRevisionKey{bar.OpenTime.UnixMilli(), bar.Revision}
		if old, ok := payloads[key]; ok && liveSourceBar(old) != liveSourceBar(bar) {
			return errors.New("conflicting historical canonical revision in batch")
		}
		wanted[key] = struct{}{}
		payloads[key] = bar
	}
	found, err := s.readDependencyRevisionSetLocked(path, first.InstrumentID, first.Timeframe, wanted, true)
	if err != nil {
		return err
	}
	for key, old := range found {
		if liveSourceBar(old) != liveSourceBar(payloads[key]) {
			return errors.New("conflicting historical canonical dependency revision")
		}
	}
	return nil
}
