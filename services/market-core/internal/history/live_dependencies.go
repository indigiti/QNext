package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// A live reference is an append-only sequence of compact bucket proofs,
// not duplicate OHLCV. Older binaries reject this distinct schema rather
// than silently deriving an original candle from a newer correction.
const liveDependencySchema = "QNEXT.HISTORY.LIVE.DEPENDENCY/1"
const maxLiveDependencyBytes = 4 * 1024 * 1024

type liveDependencyHeader struct {
	Schema     string `json:"schema"`
	Instrument string `json:"instrument"`
	Day        string `json:"day"`
	Source     string `json:"source"`
	Target     string `json:"target"`
}

func liveDependencySource(target string) (string, bool) {
	switch target {
	case "10s", "15s", "30s", "45s":
		return "5s", true
	case "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h":
		return "1m", true
	default:
		return "", false
	}
}

// Persisted timestamps can differ on an idempotent retry. Every other
// field, including source sequence, price, volume and authority, is bound.
func liveSourceBar(bar domain.Bar) domain.Bar {
	bar.OpenTime = bar.OpenTime.UTC().Truncate(time.Millisecond)
	bar.CloseTime = bar.CloseTime.UTC().Truncate(time.Millisecond)
	bar.CreatedAt, bar.CorrectedAt = time.Time{}, time.Time{}
	return bar
}

func liveSourceDigest(bars []domain.Bar) (string, error) {
	normalized := make([]domain.Bar, len(bars))
	for i, bar := range bars {
		normalized[i] = liveSourceBar(bar)
	}
	return HistoryBarsDigest(normalized)
}

// This versioned reconstruction uses certified child boundaries instead
// of reapplying mutable exchange calendars. The live writer separately
// compares its result with the normal session-aware rollup before omission.
func reconstructLiveDependency(id, target string, children []domain.Bar, _ *candle.Engine) ([]domain.Bar, int, error) {
	tf, ok := liveDependencySource(target)
	if !ok || len(children) == 0 {
		return nil, 0, errors.New("unsupported live dependency bucket")
	}
	step, err := candle.ParseTimeframe(tf)
	if err != nil {
		return nil, 0, err
	}
	first, last := children[0], children[len(children)-1]
	if err := validateDependencyChildren(id, tf, first.OpenTime, last.CloseTime, step, children, true); err != nil {
		return nil, 0, err
	}
	bar := domain.Bar{
		InstrumentID: id, Timeframe: target, OpenTime: first.OpenTime, CloseTime: last.CloseTime,
		Open: first.Open, High: first.High, Low: first.Low, Close: last.Close,
		Final: true, AuthorityProvider: last.AuthorityProvider, Quality: first.Quality,
		VolumeStatus: "UNKNOWN", SourceSequence: last.SourceSequence,
		SyntheticVersion: last.SyntheticVersion, SourceExpiry: last.SourceExpiry,
		CandleEngineVersion: "candle-rollup-v2-incremental",
	}
	if tf == "5s" {
		bar.CandleEngineVersion = "candle-rollup-v3-canonical-5s"
	}
	knownVolume := ""
	for _, child := range children {
		if child.VolumeSource != "" {
			if knownVolume != "" && child.VolumeSource != knownVolume {
				return nil, 0, errors.New("mixed live dependency volume units")
			}
			knownVolume = child.VolumeSource
		}
		if child.AuthorityProvider != first.AuthorityProvider || child.SyntheticVersion != first.SyntheticVersion ||
			child.SourceExpiry != first.SourceExpiry {
			return nil, 0, errors.New("mixed live dependency authority")
		}
		if child.High > bar.High {
			bar.High = child.High
		}
		if child.Low < bar.Low {
			bar.Low = child.Low
		}
		bar.Volume += child.Volume
		if child.VolumeSource == "FUTURES_PROXY" {
			bar.VolumeSource, bar.VolumeStatus = "FUTURES_PROXY", "OBSERVED"
		}
		if domain.QualityRank(child.Quality) > domain.QualityRank(bar.Quality) {
			bar.Quality = child.Quality
		}
		bar.Recovered = bar.Recovered || child.Recovered
		if tf == "5s" {
			bar.CarryForward = bar.CarryForward || child.CarryForward
		}
	}
	if first.VolumeSource != "" && first.VolumeSource != "FUTURES_PROXY" {
		same := true
		for _, child := range children[1:] {
			same = same && child.VolumeSource == first.VolumeSource && child.VolumeStatus == first.VolumeStatus
		}
		if same {
			bar.VolumeSource, bar.VolumeStatus = first.VolumeSource, first.VolumeStatus
		}
	}
	return []domain.Bar{bar}, 0, nil
}

func buildLiveDependency(target domain.Bar, children []domain.Bar) (CanonicalDependency, error) {
	// Normalize target metadata once. A producer without creation time
	// gets a deterministic timestamp, including after a failed fsync retry.
	if target.CreatedAt.IsZero() {
		target.CreatedAt = target.CloseTime
	}
	target = fromBar(target).toBar()
	normalized := make([]domain.Bar, len(children))
	for i, child := range children {
		normalized[i] = liveSourceBar(child)
	}
	rebuilt, _, err := reconstructLiveDependency(target.InstrumentID, target.Timeframe, normalized, nil)
	if err != nil {
		return CanonicalDependency{}, err
	}
	rebuilt[0].CreatedAt, rebuilt[0].CorrectedAt = target.CreatedAt, target.CorrectedAt
	want, err := HistoryBarsDigest([]domain.Bar{target})
	if err != nil {
		return CanonicalDependency{}, err
	}
	got, err := HistoryBarsDigest(rebuilt)
	if err != nil || got != want {
		return CanonicalDependency{}, errors.New("frozen live dependency parity mismatch")
	}
	// The exact normalized children were already produced for reconstruction.
	sourceHash, err := HistoryBarsDigest(normalized)
	if err != nil {
		return CanonicalDependency{}, err
	}
	revisions := make([]uint32, len(children))
	for i, child := range children {
		revisions[i] = child.Revision
	}
	return CanonicalDependency{OpenMS: target.OpenTime.UnixMilli(), CloseMS: target.CloseTime.UnixMilli(),
		Revisions: revisions, SourceHash: sourceHash, TargetHash: want,
		CreatedMS: unixMilliOrZero(target.CreatedAt), CorrectedMS: unixMilliOrZero(target.CorrectedAt)}, nil
}

func isLiveDependencyReference(raw []byte) bool {
	return bytes.HasPrefix(raw, []byte(`{"schema":"`+liveDependencySchema+`",`))
}

// Keep ordinary archive limits unchanged, but recognize the live journal
// header before allowing a larger bounded read. Shared file locking prevents
// readers from observing an in-progress append.
func readHistoryReference(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxLiveDependencyBytes {
		return nil, errors.New("unsafe history reference")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if err := lockHistoryFile(file, false); err != nil {
		return nil, err
	}
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) || current.Size() > maxLiveDependencyBytes {
		return nil, errors.New("history reference identity changed")
	}
	// Allocate from the locked file size, not the archive limit. Large
	// references must pass the live schema gate before allocating the
	// journal buffer. A changed length fails closed instead of truncating.
	size := int(current.Size())
	var raw []byte
	offset := 0
	if size > maxRetiredReferenceBytes {
		var prefix [len(`{"schema":"` + liveDependencySchema + `",`)]byte
		if _, err := io.ReadFull(file, prefix[:]); err != nil {
			return nil, err
		}
		if !isLiveDependencyReference(prefix[:]) {
			return nil, errors.New("history archive reference exceeds limit")
		}
		raw = make([]byte, size)
		offset = copy(raw, prefix[:])
	} else {
		raw = make([]byte, size)
	}
	if _, err := io.ReadFull(file, raw[offset:]); err != nil {
		return nil, err
	}
	var extra [1]byte
	if n, err := file.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, errors.New("history reference length changed")
	}
	return raw, nil
}

func (s *Store) readLiveDependencyDay(id, target string, day time.Time, raw []byte) (map[string]domain.Bar, error) {
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		return nil, errors.New("incomplete live dependency reference")
	}
	headerLine, rest, ok := bytes.Cut(raw, []byte{'\n'})
	var header liveDependencyHeader
	if !ok || json.Unmarshal(headerLine, &header) != nil || header.Schema != liveDependencySchema ||
		header.Instrument != id || header.Target != target || header.Day != day.UTC().Format("2006-01-02") {
		return nil, errors.New("invalid live dependency reference identity")
	}
	proof := CanonicalDependencyDay{Schema: header.Schema, Instrument: id, Target: target, Day: header.Day, Source: header.Source}
	var previous []byte
	for len(rest) > 0 {
		line, tail, ok := bytes.Cut(rest, []byte{'\n'})
		rest = tail
		if !ok || len(line) == 0 || len(line) > 8192 {
			return nil, errors.New("invalid live dependency record")
		}
		// A retry after an ambiguous fsync can repeat the same proof.
		if bytes.Equal(line, previous) {
			continue
		}
		var bucket CanonicalDependency
		if len(proof.Buckets) >= 8640 || json.Unmarshal(line, &bucket) != nil {
			return nil, errors.New("invalid or unbounded live dependency record")
		}
		proof.Buckets = append(proof.Buckets, bucket)
		previous = line
	}
	bars, err := s.resolveCanonicalDependencyDay(proof, nil, nil, false)
	if err != nil {
		return nil, err
	}
	latest := make(map[string]domain.Bar, len(bars))
	for _, bar := range bars {
		latest[bar.Key()] = bar
	}
	return latest, nil
}

type liveReferenceLane struct {
	info    os.FileInfo
	overlay os.FileInfo
	close   int64
	blocked bool
}

func (p *canonicalOmission) liveReferenceEligible(state *omissionProofState, s *Store, path string, first domain.Bar) bool {
	// Compressed physical history and independent archives remain conservative.
	if _, err := os.Lstat(path + ".gz"); !os.IsNotExist(err) {
		return false
	}
	overlay, err := os.Lstat(path)
	if os.IsNotExist(err) {
		overlay = nil
	} else if err != nil || !overlay.Mode().IsRegular() || overlay.Size() > derivedMaxSourceBytes {
		return false
	}
	ref, err := os.Lstat(path + ".ref")
	key := omissionLane{first.InstrumentID, first.Timeframe}
	prior, owned := state.refs[key]
	if prior.blocked {
		return false
	}
	if !owned || prior.info == nil {
		if os.IsNotExist(err) {
			// An existing physical prefix can be kept verbatim. A compact
			// suffix may start only strictly after its validated watermark.
		} else {
			state.refs[key] = liveReferenceLane{blocked: true}
			if err != nil || !ref.Mode().IsRegular() || owned {
				return false
			}
			raw, err := readHistoryReference(path + ".ref")
			if err != nil || !isLiveDependencyReference(raw) {
				return false
			}
			bars, err := s.readLiveDependencyDay(first.InstrumentID, first.Timeframe, state.day, raw)
			after, statErr := os.Lstat(path + ".ref")
			if err != nil || statErr != nil || len(bars) == 0 || !sameDerivedFile(ref, after) {
				return false
			}
			for _, bar := range bars {
				if end := bar.CloseTime.UnixMilli(); end > prior.close {
					prior.close = end
				}
			}
			prior.info = after
		}
	} else if err != nil || !ref.Mode().IsRegular() || !sameDerivedFile(ref, prior.info) {
		state.refs[key] = liveReferenceLane{blocked: true}
		return false
	}
	// A physical correction is an overlay, not a reason to duplicate all
	// subsequent finals. Validate the bounded overlay on identity changes,
	// and never append a compact bucket overlapping ANY physical target.
	if !sameDerivedFile(overlay, prior.overlay) {
		if prior.overlay != nil && (overlay == nil || !os.SameFile(overlay, prior.overlay) ||
			overlay.Size() < prior.overlay.Size()) {
			state.refs[key] = liveReferenceLane{blocked: true}
			return false
		}
		budget := int64(derivedMaxSourceBytes)
		bars, err := s.scanDayDiskWindow(path, time.Time{}, time.Time{}, &budget)
		after, statErr := os.Lstat(path)
		afterRef, refErr := os.Lstat(path + ".ref")
		_, gzErr := os.Lstat(path + ".gz")
		stableRef := (prior.info == nil && os.IsNotExist(refErr)) ||
			(refErr == nil && sameDerivedFile(prior.info, afterRef))
		if err != nil || statErr != nil || !stableRef || !os.IsNotExist(gzErr) ||
			!sameDerivedFile(overlay, after) || len(bars) == 0 {
			state.refs[key] = liveReferenceLane{blocked: true}
			return false
		}
		for _, bar := range bars {
			if bar.InstrumentID != first.InstrumentID || bar.Timeframe != first.Timeframe || !bar.Final ||
				!bar.OpenTime.UTC().Truncate(24*time.Hour).Equal(state.day) ||
				!bar.CloseTime.After(bar.OpenTime) || bar.CloseTime.After(state.day.AddDate(0, 0, 1)) {
				state.refs[key] = liveReferenceLane{blocked: true}
				return false
			}
			if end := bar.CloseTime.UnixMilli(); end > prior.close {
				prior.close = end
			}
		}
		prior.overlay = after
	}
	state.refs[key] = prior
	return first.OpenTime.UnixMilli() >= prior.close
}

// Publish the initial reference atomically and sync its directory. Append
// subsequent compact records under the same durability contract as JSONL.
// A restart revalidates the compact base and any physical overlay before resuming.
func (p *canonicalOmission) appendLiveReference(state *omissionProofState, s *Store, path string, bars []domain.Bar, proofs []CanonicalDependency) (bool, error) {
	first := bars[0]
	key := omissionLane{first.InstrumentID, first.Timeframe}
	tf, ok := p.resolve(first.Timeframe)
	if !ok || len(proofs) != len(bars) || !p.liveReferenceEligible(state, s, path, first) {
		return false, nil
	}
	prior := state.refs[key]
	owned := prior.info != nil
	var data []byte
	if !owned {
		header, err := json.Marshal(liveDependencyHeader{Schema: liveDependencySchema, Instrument: first.InstrumentID,
			Day: state.day.Format("2006-01-02"), Source: tf, Target: first.Timeframe})
		if err != nil {
			return false, err
		}
		data = append(header, '\n')
	}
	closeMS := prior.close
	physicalBytes := 0
	for i, proof := range proofs {
		if proof.OpenMS < closeMS {
			return false, nil
		}
		closeMS = proof.CloseMS
		line, err := json.Marshal(proof)
		if err != nil {
			return false, err
		}
		data = append(data, line...)
		data = append(data, '\n')
		physical, err := json.Marshal(fromBar(bars[i]))
		if err != nil {
			return false, err
		}
		physicalBytes += len(physical) + 1
	}
	// Never create metadata that costs more than the candle it replaces.
	if len(data) >= physicalBytes {
		return false, nil
	}
	if owned && prior.info.Size()+int64(len(data)) > maxLiveDependencyBytes {
		return false, nil
	}
	source := state.sources[omissionLane{first.InstrumentID, tf}]
	if source == nil || source.blocked {
		return false, nil
	}
	if !source.synced {
		root, err := filepath.Abs(s.root)
		if err != nil {
			return false, err
		}
		sourcePath, err := filepath.Abs(s.dayPath(first.InstrumentID, tf, first.OpenTime))
		if err != nil {
			return false, err
		}
		if err := syncAdmissionPath(root, sourcePath); err != nil {
			return false, err
		}
		source.synced = true
	}
	ref := path + ".ref"
	if !owned {
		if err := os.MkdirAll(filepath.Dir(ref), 0750); err != nil {
			return false, err
		}
		temp, err := os.CreateTemp(filepath.Dir(ref), ".dependency-")
		if err != nil {
			return false, err
		}
		defer os.Remove(temp.Name())
		n, err := temp.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
		if err == nil {
			err = temp.Chmod(0640)
		}
		if err == nil {
			err = temp.Sync()
		}
		if err := errors.Join(err, temp.Close()); err != nil {
			return false, err
		}
		if err := os.Link(temp.Name(), ref); err != nil {
			return false, err
		}
		root, err := filepath.Abs(s.root)
		if err != nil {
			return false, err
		}
		absolute, err := filepath.Abs(ref)
		if err != nil {
			return false, err
		}
		if err := syncAdmissionPath(root, absolute); err != nil {
			return false, err
		}
	} else {
		file, err := os.OpenFile(ref, os.O_RDWR|os.O_APPEND, 0640)
		if err != nil {
			return false, err
		}
		info, err := file.Stat()
		if err != nil || !sameDerivedFile(info, prior.info) {
			_ = file.Close()
			return false, errors.New("live dependency reference changed before append")
		}
		err = errors.Join(appendHistoryRecords(file, data, file.Write), file.Close())
		if err != nil {
			return false, err
		}
	}
	info, err := os.Lstat(ref)
	if err != nil {
		return false, err
	}
	state.refs[key] = liveReferenceLane{info: info, overlay: prior.overlay, close: closeMS}
	return true, nil
}
