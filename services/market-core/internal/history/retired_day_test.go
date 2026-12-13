package history

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func retiredFixture(t testing.TB) (*Store, time.Time, string, []byte, []domain.Bar) {
	t.Helper()
	return retiredFixtureFor(t, "5m", false)
}

func retiredFixtureFor(t testing.TB, tf string, withDependencies bool) (*Store, time.Time, string, []byte, []domain.Bar) {
	t.Helper()
	root := t.TempDir()
	store := New(filepath.Join(root, "storage"))
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	bars, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, tf, source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(bars) == 0 {
		t.Fatalf("fixture reconstruction: %v", err)
	}
	if err := store.appendSameFileBatch(bars); err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(derivedFixtureID, tf, day)
	original, err := store.LoadDay(derivedFixtureID, tf, day)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := HistoryBarsDigest(original)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	zip := gzip.NewWriter(&packed)
	if _, err := zip.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "backup")
	relative, err := filepath.Rel(filepath.Join(store.root, "market"), path)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(backup, "market", relative+".gz")
	if err := os.MkdirAll(filepath.Dir(archive), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, packed.Bytes(), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "config"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "candle-backup-root"), []byte(backup), 0o640); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(packed.Bytes())
	receipt := retiredDayReference{Schema: retiredDaySchema, SHA256: hex.EncodeToString(sum[:]),
		Bytes: int64(packed.Len()), BarsSHA256: digest, CanonicalExact: true}
	if withDependencies {
		proof, err := store.BuildCanonicalDependencyDay(derivedFixtureID, tf, day, pipeline.HistoricalSourceTimeframe,
			pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent)
		if err != nil {
			t.Fatal(err)
		}
		receipt.Dependencies = &proof
	}
	ref, err := json.Marshal(receipt)
	if err != nil || len(ref) > maxRetiredReferenceBytes {
		t.Fatalf("reference exceeds rollback-compatible bound: %d %v", len(ref), err)
	}
	if err := os.WriteFile(path+".ref", ref, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	return store, day, archive, packed.Bytes(), original
}

func TestRetiredHistoryFullRangeAndCanonicalFallback(t *testing.T) {
	store, day, archive, packed, original := retiredFixture(t)
	// All ordinary Store readers, not just the seven-day chart adapter.
	got, err := store.LoadRange(derivedFixtureID, "5m", day.AddDate(0, 0, -10), day.AddDate(0, 0, 10))
	if err != nil || len(got) != len(original) {
		t.Fatalf("full range archive read: %d %v", len(got), err)
	}
	for i := range got {
		if got[i] != original[i] {
			t.Fatalf("archive metadata changed at %d", i)
		}
	}
	store.ConfigureRetiredReconstruction(pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != len(original) || got[0] != original[0] {
		t.Fatal("exact canonical reconstruction did not recover retired history")
	}
	if err := os.WriteFile(archive, packed, 0o640); err != nil {
		t.Fatal(err)
	}
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 7
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != len(original) || got[0] != original[0] {
		t.Fatal("changed canonical source must fall back to the exact original")
	}
	target := original[0]
	target.Revision++
	target.Volume += 7
	if err := store.AppendBar(target); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != len(original) || got[0].Volume != target.Volume || got[0].Revision != target.Revision {
		t.Fatal("repair overlay failed to merge with archived base")
	}
	// Corrupt or unavailable backup plus mismatching canonical source is
	// explicitly an error, never a partial overlay masquerading as history.
	if err := os.WriteFile(archive, []byte("corrupt"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadDay(derivedFixtureID, "5m", day); err == nil {
		t.Fatal("corrupt backup silently ignored")
	}
}

func BenchmarkRetiredHistoryRange(b *testing.B) {
	store, day, _, _, _ := retiredFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bars, err := store.LoadRange(derivedFixtureID, "5m", day.AddDate(0, 0, -10), day.AddDate(0, 0, 10))
		if err != nil || len(bars) != 75 {
			b.Fatal("invalid archive read", err)
		}
	}
}

func TestRetiredDependenciesPreserveOriginalAndBackupFallback(t *testing.T) {
	store, day, archive, packed, original := retiredFixtureFor(t, "1h", true)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 7
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	store = New(store.root)
	store.ConfigureRetiredReconstruction(pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDay(derivedFixtureID, "1h", day)
	if err != nil || len(got) != len(original) {
		t.Fatalf("revision dependency recovery: %d %v", len(got), err)
	}
	for i := range got {
		if got[i] != original[i] {
			t.Fatalf("recovered bar changed at %d", i)
		}
	}
	if err := os.WriteFile(archive, packed, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(store.dayPath(derivedFixtureID, "1m", day)); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadDay(derivedFixtureID, "1h", day)
	if err != nil || len(got) != len(original) || got[0] != original[0] {
		t.Fatal("missing revision history must fall back to original archive")
	}
}

func TestRetiredArchiveRejectsDifferentPartition(t *testing.T) {
	store, day, _, _, _ := retiredFixture(t)
	original := store.dayPath(derivedFixtureID, "5m", day)
	other := store.dayPath(derivedFixtureID, "3m", day)
	raw, err := os.ReadFile(original + ".ref")
	if err != nil {
		t.Fatal(err)
	}
	archiveRoot := filepath.Join(filepath.Dir(store.root), "backup", "market")
	relative, err := filepath.Rel(filepath.Join(store.root, "market"), original)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := os.ReadFile(filepath.Join(archiveRoot, relative+".gz"))
	if err != nil {
		t.Fatal(err)
	}
	relative, err = filepath.Rel(filepath.Join(store.root, "market"), other)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(archiveRoot, relative+".gz")
	for _, dir := range []string{filepath.Dir(other), filepath.Dir(archive)} {
		if err := os.MkdirAll(dir, 0750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(other+".ref", raw, 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, packed, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadDay(derivedFixtureID, "3m", day); err == nil {
		t.Fatal("verified archive from wrong timeframe was accepted")
	}
}
