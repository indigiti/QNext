package history

import (
	"crypto/sha256"
	"encoding/hex"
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
)

const retiredDaySchema = "QNEXT.HISTORY.RETIRED/1"

// Bound optional compact dependency evidence. Legacy references stay valid.
const maxRetiredReferenceBytes = 4096

type retiredDayReference struct {
	Schema         string                  `json:"schema"`
	SHA256         string                  `json:"sha256"`
	Bytes          int64                   `json:"bytes"`
	BarsSHA256     string                  `json:"bars_sha256"`
	CanonicalExact bool                    `json:"canonical_exact"`
	Dependencies   *CanonicalDependencyDay `json:"dependencies,omitempty"`
}

// ConfigureRetiredReconstruction is called once, before serving readers.
// Other Store users can always read the verified external original.
func (s *Store) ConfigureRetiredReconstruction(resolve HistoricalSourceResolver, reconstruct HistoricalReconstructor) {
	s.retiredResolve = resolve
	s.retiredReconstruct = reconstruct
}

// HistoryBarsDigest includes every normalized Bar field, in chronological
// order. It is deliberately stricter than price/volume parity.
func HistoryBarsDigest(bars []domain.Bar) (string, error) {
	data, err := json.Marshal(bars)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func validHistoryDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func readSmallHistoryFile(path string, max int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, errors.New("unsafe history metadata file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, errors.New("history metadata exceeds limit")
	}
	return raw, nil
}

// readRetiredDay tries the canonical reconstruction only when the original
// was certified byte-for-byte at the normalized Bar level. On any mismatch,
// read the immutable backup instead. A missing or corrupt backup is an error,
// never a silently missing day. The caller merges later local corrections.
func (s *Store) readRetiredDay(id, target string, day time.Time, path string) (map[string]domain.Bar, error) {
	raw, err := readHistoryReference(path + ".ref")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if isLiveDependencyReference(raw) {
		return s.readLiveDependencyDay(id, target, day, raw)
	}
	var ref retiredDayReference
	if len(raw) > maxRetiredReferenceBytes || json.Unmarshal(raw, &ref) != nil || ref.Schema != retiredDaySchema ||
		ref.Bytes <= 0 || ref.Bytes > 32*1024*1024 || !validHistoryDigest(ref.SHA256) ||
		!validHistoryDigest(ref.BarsSHA256) {
		return nil, errors.New("invalid retired history reference")
	}
	if ref.CanonicalExact && s.retiredResolve != nil && s.retiredReconstruct != nil {
		if bars := s.reconstructRetiredDay(id, target, day, ref.BarsSHA256); bars != nil {
			return bars, nil
		}
	}
	// A certified revision manifest can recover the original target even
	// when current source revisions differ. Any failure retains the existing
	// independent archive fallback, including after canonical compaction.
	if proof := ref.Dependencies; proof != nil && s.retiredResolve != nil && s.retiredReconstruct != nil &&
		proof.Instrument == id && proof.Target == target && proof.Day == day.UTC().Format("2006-01-02") {
		if bars, err := s.resolveCanonicalDependencyDay(*proof, s.retiredResolve, s.retiredReconstruct, false); err == nil {
			if digest, err := HistoryBarsDigest(bars); err == nil && digest == ref.BarsSHA256 {
				result := make(map[string]domain.Bar, len(bars))
				for _, bar := range bars {
					result[bar.Key()] = bar
				}
				return result, nil
			}
		}
	}
	raw, err = readSmallHistoryFile(filepath.Join(filepath.Dir(s.root), "config", "candle-backup-root"), 4096)
	if err != nil {
		return nil, errors.New("retired history backup configuration unavailable")
	}
	base := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(base) || filepath.Clean(base) != base || base == string(filepath.Separator) {
		return nil, errors.New("invalid retired history backup root")
	}
	resolved, err := filepath.EvalSymlinks(base)
	if err != nil || resolved != base {
		return nil, errors.New("retired history backup mount unavailable")
	}
	relative, err := filepath.Rel(filepath.Join(s.root, "market"), path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, errors.New("invalid retired history path")
	}
	archive := filepath.Join(base, "market", relative+".gz")
	resolved, err = filepath.EvalSymlinks(archive)
	if err != nil || resolved != archive {
		return nil, errors.New("retired history archive unavailable")
	}
	file, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != ref.Bytes {
		return nil, errors.New("retired history archive size mismatch")
	}
	hash := sha256.New()
	latest := make(map[string]domain.Bar)
	// The offline retirement worker certifies at most 32 MiB decoded.
	// Apply the same bound on every recovery, including hostile gzip expansion.
	budget := int64(derivedMaxSourceBytes)
	if err := scanHistoryFileWindow(io.TeeReader(file, hash), true, latest, time.Time{}, time.Time{}, &budget); err != nil {
		return nil, fmt.Errorf("decode retired history: %w", err)
	}
	for _, bar := range latest {
		if bar.InstrumentID != id || bar.Timeframe != target || !bar.Final ||
			!bar.OpenTime.UTC().Truncate(24*time.Hour).Equal(day.UTC().Truncate(24*time.Hour)) {
			return nil, errors.New("retired history partition identity mismatch")
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != ref.SHA256 {
		return nil, errors.New("retired history archive checksum mismatch")
	}
	digest, err := HistoryBarsDigest(sortedBars(latest))
	if err != nil || digest != ref.BarsSHA256 {
		return nil, errors.New("retired history normalized checksum mismatch")
	}
	return latest, nil
}

func (s *Store) reconstructRetiredDay(id, target string, day time.Time, expected string) map[string]domain.Bar {
	sourceTF, ok := s.retiredResolve(target)
	if !ok || (sourceTF != "5s" && sourceTF != "1m") || sourceTF == target {
		return nil
	}
	path := s.dayPath(id, sourceTF, day)
	if _, err := os.Lstat(path + ".ref"); !os.IsNotExist(err) {
		return nil
	}
	before, ok := derivedSourceFiles(path)
	if !ok {
		return nil
	}
	// No target stripe is held: canonical and target paths may hash to
	// the same stripe. Read only the physical canonical source.
	// Use the same decoded-byte bound as interactive reconstruction. A gzip
	// source can be small on disk but expand far beyond the memory budget.
	budget := int64(derivedMaxSourceBytes)
	source, err := s.loadDayDisk(id, sourceTF, day, &budget)
	if err != nil || len(source) == 0 {
		return nil
	}
	bars, incomplete, err := s.retiredReconstruct(id, target, source, candle.New("retired-history"))
	after, stable := derivedSourceFiles(path)
	if err != nil || incomplete != 0 || len(bars) == 0 || !stable || !before.equal(after) {
		return nil
	}
	digest, err := HistoryBarsDigest(bars)
	if err != nil || digest != expected {
		return nil
	}
	result := make(map[string]domain.Bar, len(bars))
	for _, bar := range bars {
		result[bar.Key()] = bar
	}
	return result
}
