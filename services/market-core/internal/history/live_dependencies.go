package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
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
	if err := validateDependencyChildren(id, tf, first.OpenTime, last.CloseTime, step, children); err != nil {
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
	for _, child := range children {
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
	return []domain.Bar{bar}, 0, nil
}

func buildLiveDependency(target domain.Bar, children []domain.Bar) (CanonicalDependency, error) {
	// Normalize target metadata once. A producer without creation time
	// gets a deterministic timestamp, including after a failed fsync retry.
	if target.CreatedAt.IsZero() {
		target.CreatedAt = target.CloseTime
	}
	target = fromBar(target).toBar()
	rebuilt, _, err := reconstructLiveDependency(target.InstrumentID, target.Timeframe, children, nil)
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
	sourceHash, err := liveSourceDigest(children)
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
	prefix := make([]byte, maxRetiredReferenceBytes+1)
	n, err := io.ReadFull(file, prefix)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	raw := prefix[:n]
	if n <= maxRetiredReferenceBytes {
		return raw, nil
	}
	if !isLiveDependencyReference(raw) {
		return nil, errors.New("history archive reference exceeds limit")
	}
	rest, err := io.ReadAll(io.LimitReader(file, maxLiveDependencyBytes+1-int64(n)))
	if err != nil || n+len(rest) > maxLiveDependencyBytes {
		return nil, errors.New("live dependency reference exceeds limit")
	}
	return append(raw, rest...), nil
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
