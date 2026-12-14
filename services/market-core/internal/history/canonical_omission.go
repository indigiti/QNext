package history

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

// Verified omission is deliberately fail-closed: a fresh, exclusively owned
// source partition and exact durable children are required. No disk scan or
// unbounded source cache is introduced into the write path.
type canonicalOmission struct {
	from        time.Time
	ids         map[string]bool
	resolve     HistoricalSourceResolver
	reconstruct HistoricalReconstructor
	equal       func(domain.Bar, domain.Bar) bool
	permanent   bool
	utcIDs      map[string]bool
	proofs      [8]omissionProofState

	omitted atomic.Uint64
	held    atomic.Uint64

	heldTarget     atomic.Uint64
	heldSource     atomic.Uint64
	heldMixed      atomic.Uint64
	heldProof      atomic.Uint64
	heldReference  atomic.Uint64
	proofLockCount atomic.Uint64
	proofLockWait  atomic.Uint64
	proofLockHold  atomic.Uint64
}

// All timeframes of the same physical instrument namespace share a proof
// lock. Independent namespaces can progress without waiting for disk I/O on
// another shard. The fixed array bounds lock and map cardinality.
type omissionProofState struct {
	mu      sync.Mutex
	day     time.Time
	sources map[omissionLane]*durableSourceLane
	refs    map[omissionLane]liveReferenceLane
}

func (p *canonicalOmission) proofState(id string) *omissionProofState {
	component := safeComponent(id)
	hash := uint32(2166136261)
	for i := 0; i < len(component); i++ {
		hash = (hash ^ uint32(component[i])) * 16777619
	}
	return &p.proofs[hash%uint32(len(p.proofs))]
}

type omissionLane struct {
	id, tf string
}

type durableSourceLane struct {
	blocked bool
	info    derivedSourceIdentity
	bars    []domain.Bar
	step    time.Duration
	synced  bool
	high    time.Time
}

type VerifiedOmissionStats struct {
	Enabled             bool      `json:"enabled"`
	From                time.Time `json:"from_utc,omitempty"`
	Omitted             uint64    `json:"omitted_records"`
	Held                uint64    `json:"held_candidate_records"`
	DurableDependencies bool      `json:"durable_dependencies"`
	HeldTarget          uint64    `json:"held_target_records"`
	HeldSource          uint64    `json:"held_source_records"`
	HeldMixed           uint64    `json:"held_mixed_records"`
	HeldProof           uint64    `json:"held_proof_records"`
	HeldReference       uint64    `json:"held_reference_records"`
	ProofLockCount      uint64    `json:"proof_lock_count"`
	ProofLockWaitNS     uint64    `json:"proof_lock_wait_ns"`
	ProofLockHoldNS     uint64    `json:"proof_lock_hold_ns"`
}

// Configure before any producer starts, with the same read cutover and
// instrument scope. The existing reader reconstructs only the latest 30
// requested days, so a verified rolling intraday retention policy is required.
func (s *Store) EnableVerifiedCanonicalOmission(from time.Time, ids map[string]bool,
	resolve HistoricalSourceResolver, reconstruct HistoricalReconstructor, equal func(domain.Bar, domain.Bar) bool) error {
	if s == nil || s.permanentHistory || (!s.rollingExpiry && !retention.Enabled()) {
		return errors.New("verified omission requires configured rolling intraday retention")
	}
	if from.IsZero() || !from.Equal(from.UTC().Truncate(24*time.Hour)) ||
		resolve == nil || reconstruct == nil || equal == nil {
		return errors.New("verified omission requires a UTC cutover and parity contract")
	}
	if s.omission != nil {
		return errors.New("verified omission is already configured")
	}
	selected := make(map[string]bool)
	for id, enabled := range ids {
		if !enabled {
			continue
		}
		if !(strings.HasPrefix(id, "NSE:") || strings.HasPrefix(id, "BSE:") || strings.HasPrefix(id, "QNEXT:")) {
			return errors.New("verified omission requires explicitly configured Indian live identities")
		}
		selected[id] = true
	}
	if len(selected) == 0 || len(selected) > 32 {
		return errors.New("verified omission requires 1 to 32 explicit identities")
	}
	s.omission = &canonicalOmission{from: from.UTC(), ids: selected, resolve: resolve, reconstruct: reconstruct, equal: equal}
	return nil
}

// EnablePermanentDependencyOmission is an explicit migration gate. It
// requires permanent source retention, a matching reconstruction contract
// and exclusively managed writers. Unproven targets remain physical.
func (s *Store) EnablePermanentDependencyOmission(from time.Time, ids, utcIDs map[string]bool,
	resolve HistoricalSourceResolver, reconstruct HistoricalReconstructor, equal func(domain.Bar, domain.Bar) bool) error {
	if s == nil || !s.permanentHistory || s.omission != nil || from.IsZero() ||
		!from.Equal(from.UTC().Truncate(24*time.Hour)) || resolve == nil || reconstruct == nil || equal == nil {
		return errors.New("permanent dependency omission requires permanent retention and explicit UTC cutover")
	}
	raw, err := readSmallHistoryFile(filepath.Join(filepath.Dir(s.root), "config", "canonical-candles-permanent"), 128)
	if err != nil || strings.TrimSpace(string(raw)) != "PERMANENT CANONICAL HISTORY/1" {
		return errors.New("permanent dependency omission requires the verified activation marker")
	}
	selected, continuous := make(map[string]bool), make(map[string]bool)
	paths := make(map[string]bool)
	for id, enabled := range ids {
		if !enabled {
			continue
		}
		component := safeComponent(id)
		if id == "" || len(id) > 128 || paths[component] ||
			(!utcIDs[id] && !(strings.HasPrefix(id, "NSE:") || strings.HasPrefix(id, "BSE:") || strings.HasPrefix(id, "QNEXT:"))) {
			return errors.New("invalid or colliding canonical dependency identity")
		}
		paths[component], selected[id], continuous[id] = true, true, utcIDs[id]
	}
	if len(selected) == 0 || len(selected) > 32 {
		return errors.New("permanent dependency omission requires 1 to 32 configured identities")
	}
	s.omission = &canonicalOmission{from: from.UTC(), ids: selected, utcIDs: continuous, resolve: resolve,
		reconstruct: reconstruct, equal: equal, permanent: true}
	return nil
}

func (s *Store) VerifiedCanonicalOmissionStats() VerifiedOmissionStats {
	if s.omission == nil {
		return VerifiedOmissionStats{}
	}
	p := s.omission
	return VerifiedOmissionStats{Enabled: true, From: p.from, Omitted: p.omitted.Load(), Held: p.held.Load(), DurableDependencies: p.permanent,
		HeldTarget: p.heldTarget.Load(), HeldSource: p.heldSource.Load(), HeldMixed: p.heldMixed.Load(),
		HeldProof: p.heldProof.Load(), HeldReference: p.heldReference.Load(), ProofLockCount: p.proofLockCount.Load(),
		ProofLockWaitNS: p.proofLockWait.Load(), ProofLockHoldNS: p.proofLockHold.Load()}
}

func (s *Store) omissionScoped(bar domain.Bar) bool {
	p := s.omission
	return p != nil && p.ids[bar.InstrumentID] && !bar.OpenTime.Before(p.from) && s.isCurrentDay(bar.OpenTime)
}

func (s *Store) omissionCandidate(bar domain.Bar) bool {
	if !s.omissionScoped(bar) {
		return false
	}
	class := domain.ClassifyCandleStorage(bar)
	return class == domain.StorageDerivedCandidate || (s.omission.permanent &&
		class == domain.StorageIndependentSeconds && bar.Final && bar.Revision == 0 && !bar.Corrected &&
		(bar.Quality == domain.QualityGood || bar.Quality == domain.QualityRecovered))
}

// Potentially omitted finals must not enter the authoritative target cache
// before the durable writer decides. Otherwise an omitted cache entry could
// mask a later canonical correction until the process restarts.
func (s *Store) observeAcceptedBar(bar domain.Bar) {
	if !s.omissionCandidate(bar) {
		s.observeBar(bar)
	}
}

func partitionMissing(path string) bool {
	for _, name := range []string{path, path + ".gz", path + ".ref"} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// All callers of the shared append path serialize scoped evidence changes.
// Non-scoped writes retain the old path with no proof cache or additional I/O.
func (s *Store) appendVerifiedBatch(bars []domain.Bar) error {
	p := s.omission
	first := bars[0]
	path := s.dayPath(first.InstrumentID, first.Timeframe, first.OpenTime)
	for _, bar := range bars {
		if err := validateBar(bar); err != nil {
			return err
		}
		if s.dayPath(bar.InstrumentID, bar.Timeframe, bar.OpenTime) != path ||
			bar.InstrumentID != first.InstrumentID || bar.Timeframe != first.Timeframe {
			return errors.New("history batch must target one file")
		}
	}
	// Canonical 1s, independent seconds, calendar bars and protected-only
	// batches do not need the proof mutex or filesystem identity checks.
	_, targetSupported := p.resolve(first.Timeframe)
	needsProof := first.Timeframe == "5s" || first.Timeframe == "1m" || (p.permanent && targetSupported)
	for _, bar := range bars {
		needsProof = needsProof || s.omissionCandidate(bar)
	}
	if !needsProof {
		return s.appendPhysicalBatch(bars)
	}
	state := p.proofState(first.InstrumentID)
	lockStart := time.Now()
	state.mu.Lock()
	acquired := time.Now()
	p.proofLockCount.Add(1)
	p.proofLockWait.Add(uint64(acquired.Sub(lockStart)))
	defer func() {
		p.proofLockHold.Add(uint64(time.Since(acquired)))
		state.mu.Unlock()
	}()
	day := first.OpenTime.UTC().Truncate(24 * time.Hour)
	if !s.isCurrentDay(first.OpenTime) || day.Before(state.day) {
		return s.appendPhysicalBatch(bars)
	}
	if !day.Equal(state.day) {
		state.day = day
		state.sources = make(map[omissionLane]*durableSourceLane)
		state.refs = make(map[omissionLane]liveReferenceLane)
	}

	// An existing or externally modified source partition is not exclusively
	// proven by this process. Retain writes for that lane until the next day.
	var lane *durableSourceLane
	if first.Timeframe == "5s" || first.Timeframe == "1m" {
		key := omissionLane{first.InstrumentID, first.Timeframe}
		lane = state.sources[key]
		if lane == nil {
			lane = &durableSourceLane{blocked: !partitionMissing(path), step: 5 * time.Second}
			size := 16
			if first.Timeframe == "1m" {
				lane.step, size = time.Minute, 256
			}
			if !lane.blocked {
				lane.bars = make([]domain.Bar, size)
			} else if p.permanent {
				// A bounded, stable physical source can be adopted after
				// startup repair or restart. A failed proof stays blocked.
				p.hydrateSource(state, s, path, first, lane, size)
			}
			state.sources[key] = lane
		} else if !lane.blocked {
			info, ok := derivedSourceFiles(path)
			if !ok || !lane.info.equal(info) {
				lane.blocked, lane.bars = true, nil
			}
		}
	}

	if p.permanent && lane != nil {
		// Do not allow a same-revision source overwrite to invalidate
		// already-published dependency evidence. Chronological finals
		// use the bounded ring; older revisions require exact disk proof.
		if err := p.checkSourceRevisions(s, path, lane, bars); err != nil {
			return err
		}
	}

	// Never omit a partial batch, a protected correction, or a target with
	// existing durable history. That conservative target guard preserves
	// mixed-day authority without scanning disk on each derived final.
	allProven := false
	if lane == nil {
		if p.permanent {
			allProven = p.liveReferenceEligible(state, s, path, first)
		} else {
			allProven = partitionMissing(path)
		}
	}
	var candidates uint64
	var proofs []CanonicalDependency
	var holdReason *atomic.Uint64
	if !allProven {
		holdReason = &p.heldTarget
	}
	for _, bar := range bars {
		if s.omissionCandidate(bar) {
			candidates++
			if allProven {
				children := p.provenChildren(state, s, bar)
				if len(children) == 0 {
					allProven = false
					holdReason = &p.heldSource
				} else if p.permanent {
					proof, err := buildLiveDependency(bar, children)
					if err != nil {
						allProven = false
						holdReason = &p.heldProof
					} else {
						proofs = append(proofs, proof)
					}
				}
			}
		} else {
			allProven = false
			holdReason = &p.heldMixed
		}
	}
	if allProven && candidates == uint64(len(bars)) {
		if !p.permanent {
			p.omitted.Add(candidates)
			return nil
		}
		written, err := p.appendLiveReference(state, s, path, bars, proofs)
		if err != nil {
			return err
		}
		if written {
			p.omitted.Add(candidates)
			return nil
		}
		holdReason = &p.heldReference
	}

	if err := s.appendPhysicalBatch(bars); err != nil {
		return err
	}
	p.held.Add(candidates)
	if holdReason != nil && candidates > 0 {
		holdReason.Add(candidates)
	}
	if lane != nil && !lane.blocked {
		info, ok := derivedSourceFiles(path)
		if !ok || info.plain == nil || info.compressed != nil {
			lane.blocked, lane.bars = true, nil
		} else {
			lane.info = info
			for _, bar := range bars {
				if bar.OpenTime.After(lane.high) {
					lane.high = bar.OpenTime
				}
				slot := lane.slot(bar.OpenTime)
				old := lane.bars[slot]
				if old.OpenTime.IsZero() || old.OpenTime.Before(bar.OpenTime) ||
					(old.OpenTime.Equal(bar.OpenTime) && bar.Revision >= old.Revision) {
					lane.bars[slot] = bar
				}
			}
		}
	}
	for _, bar := range bars {
		if s.omissionCandidate(bar) {
			s.observeBar(bar)
		}
	}
	return nil
}

func (l *durableSourceLane) slot(at time.Time) int {
	n := at.Unix() / int64(l.step/time.Second)
	return int((n%int64(len(l.bars)) + int64(len(l.bars))) % int64(len(l.bars)))
}

func (p *canonicalOmission) provenChildren(state *omissionProofState, s *Store, target domain.Bar) []domain.Bar {
	tf, supported := p.resolve(target.Timeframe)
	if !supported {
		return nil
	}
	lane := state.sources[omissionLane{target.InstrumentID, tf}]
	if lane == nil || lane.blocked || len(lane.bars) == 0 {
		return nil
	}
	info, ok := derivedSourceFiles(s.dayPath(target.InstrumentID, tf, target.OpenTime))
	if !ok || !lane.info.equal(info) {
		lane.blocked, lane.bars = true, nil
		return nil
	}
	width := target.CloseTime.Sub(target.OpenTime)
	if width <= 0 || width%lane.step != 0 || width/lane.step > time.Duration(len(lane.bars)) {
		return nil
	}
	if !target.CloseTime.Add(-time.Nanosecond).UTC().Truncate(24 * time.Hour).Equal(state.day) {
		return nil
	}
	children := make([]domain.Bar, 0, int(width/lane.step))
	for at := target.OpenTime; at.Before(target.CloseTime); at = at.Add(lane.step) {
		bar := lane.bars[lane.slot(at)]
		if !bar.OpenTime.Equal(at) || !bar.CloseTime.Equal(at.Add(lane.step)) ||
			bar.InstrumentID != target.InstrumentID || bar.Timeframe != tf || !bar.Final ||
			(bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered) ||
			(!p.permanent && bar.VolumeSource != "" && bar.VolumeSource != "FUTURES_PROXY") {
			return nil
		}
		children = append(children, bar)
	}
	policy := candle.New("verified-omission")
	if p.utcIDs[target.InstrumentID] {
		policy = candle.NewWithUTCInstruments("verified-omission", p.utcIDs)
	}
	derived, incomplete, err := p.reconstruct(target.InstrumentID, target.Timeframe, children, policy)
	if err != nil || incomplete != 0 || len(derived) != 1 || !p.equal(target, derived[0]) {
		return nil
	}
	return children
}

func (p *canonicalOmission) hydrateSource(state *omissionProofState, s *Store, path string, first domain.Bar, lane *durableSourceLane, size int) {
	before, ok := derivedSourceFiles(path)
	if !ok || before.plain == nil || before.compressed != nil {
		return
	}
	// Adopt only the newest bounded suffix, but validate the complete
	// source file's identity and the exact revisions in that suffix.
	budget := int64(derivedMaxSourceBytes)
	latest, err := s.scanDayDiskWindow(path, time.Time{}, time.Time{}, &budget)
	if err != nil || len(latest) == 0 || len(latest) > 17280 {
		return
	}
	all := sortedBars(latest)
	wanted := make(map[int64]uint32)
	if len(all) > size {
		all = all[len(all)-size:]
	}
	for _, bar := range all {
		if bar.InstrumentID != first.InstrumentID || bar.Timeframe != first.Timeframe || !bar.Final ||
			!bar.OpenTime.UTC().Truncate(24*time.Hour).Equal(state.day) {
			return
		}
		wanted[bar.OpenTime.UnixMilli()] = bar.Revision
	}
	found, err := s.readDependencyRevisions(path, first.InstrumentID, first.Timeframe, wanted, true)
	after, stable := derivedSourceFiles(path)
	if err != nil || !stable || !before.equal(after) || len(found) != len(wanted) {
		return
	}
	lane.bars = make([]domain.Bar, size)
	for _, bar := range all {
		if liveSourceBar(found[bar.OpenTime.UnixMilli()]) != liveSourceBar(bar) {
			lane.bars = nil
			return
		}
		lane.bars[lane.slot(bar.OpenTime)] = bar
	}
	lane.high = all[len(all)-1].OpenTime
	lane.info, lane.blocked = after, false
}

func (p *canonicalOmission) checkSourceRevisions(s *Store, path string, lane *durableSourceLane, bars []domain.Bar) error {
	// A single chronological source final cannot conflict with an older
	// revision after the file identity and exclusive ownership checks above.
	if len(bars) == 1 && !lane.blocked && bars[0].OpenTime.After(lane.high) {
		return nil
	}
	type revisionKey struct {
		at  int64
		rev uint32
	}
	seen := make(map[revisionKey]domain.Bar)
	var wanted map[uint32]map[int64]uint32
	for _, bar := range bars {
		key := revisionKey{bar.OpenTime.UnixMilli(), bar.Revision}
		if prior, ok := seen[key]; ok && liveSourceBar(prior) != liveSourceBar(bar) {
			return errors.New("conflicting canonical source revision in batch")
		}
		seen[key] = bar
		if !lane.blocked && bar.OpenTime.After(lane.high) {
			continue
		}
		if !lane.blocked && len(lane.bars) > 0 {
			prior := lane.bars[lane.slot(bar.OpenTime)]
			if prior.OpenTime.Equal(bar.OpenTime) && prior.Revision == bar.Revision {
				if liveSourceBar(prior) != liveSourceBar(bar) {
					return errors.New("conflicting canonical source revision")
				}
				continue
			}
		}
		// Group repair batches by revision, avoiding one full file scan
		// per older candle. Ordinary chronological finals never scan.
		if wanted == nil {
			wanted = make(map[uint32]map[int64]uint32)
		}
		group := wanted[bar.Revision]
		if group == nil {
			group = make(map[int64]uint32)
			wanted[bar.Revision] = group
		}
		group[key.at] = key.rev
	}
	for rev, group := range wanted {
		found, err := s.readDependencyRevisions(path, bars[0].InstrumentID, bars[0].Timeframe, group, true)
		if err != nil {
			return err
		}
		for at, prior := range found {
			if liveSourceBar(prior) != liveSourceBar(seen[revisionKey{at, rev}]) {
				return errors.New("conflicting durable canonical source revision")
			}
		}
	}
	return nil
}
