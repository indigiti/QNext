package history

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func TestLiveDependencyReferenceReadsAfterRestartAndCorrection(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) != 375 {
		t.Fatal("source fixture", err)
	}
	targets, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source, candle.New("fixture"))
	if err != nil || incomplete != 0 || len(targets) != 75 {
		t.Fatal("target fixture", err)
	}
	header, err := json.Marshal(liveDependencyHeader{Schema: liveDependencySchema, Instrument: derivedFixtureID,
		Day: day.Format("2006-01-02"), Source: "1m", Target: "5m"})
	if err != nil {
		t.Fatal(err)
	}
	raw := append(header, '\n')
	for i, target := range targets {
		bucket, err := buildLiveDependency(target, source[i*5:(i+1)*5])
		if err != nil {
			t.Fatal(err)
		}
		line, err := json.Marshal(bucket)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, line...)
		raw = append(raw, '\n')
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".ref", raw, 0640); err != nil {
		t.Fatal(err)
	}
	// A crash after compact publication and before journal acknowledgement
	// must not duplicate a target or lose a later physical correction.
	replayed := targets[0]
	if err := store.CommitAdmissionBar(replayed); err != nil {
		t.Fatal("replay compact base", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("compact replay duplicated the original candle", err)
	}
	// Duplicate source retries may have different persistence timestamps.
	retry := source[0]
	retry.CreatedAt = retry.CreatedAt.Add(time.Second)
	if err := store.AppendBar(retry); err != nil {
		t.Fatal(err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 100
	correction.Corrected = true
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	store = New(store.root)
	fixedCurrentDay(store, day.AddDate(0, 0, 2))
	got, err := store.LoadRange(derivedFixtureID, "5m", day.AddDate(0, 0, -40), day.AddDate(0, 0, 1))
	want := make([]domain.Bar, len(targets))
	for i, target := range targets {
		want[i] = fromBar(target).toBar()
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("original compact history lost after source correction: %v", err)
	}
	key := cacheSeriesKey(derivedFixtureID, "5m") + "\x00" + day.Format("2006-01-02")
	entry, cached := store.closed.entries[key]
	if !cached || store.closed.count != len(targets) {
		t.Fatal("verified closed dependency not cached")
	}
	got, err = store.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || !reflect.DeepEqual(got, want) || store.closed.entries[key].at != entry.at {
		t.Fatal("warm dependency range did not reuse verified snapshot", err)
	}
	// An appended source revision invalidates the cache even though the
	// frozen dependency still resolves to the earlier revision.
	nextSource := correction
	nextSource.Revision++
	nextSource.Volume++
	if err := store.AppendBar(nextSource); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || !reflect.DeepEqual(got, want) || store.closed.entries[key].identity.equal(entry.identity) {
		t.Fatal("dependency cache failed source revision invalidation", err)
	}
	target := targets[0]
	target.Revision++
	target.Corrected = true
	target.Volume += 100
	if err := store.CommitAdmissionBar(target); err != nil {
		t.Fatal(err)
	}
	if err := store.CommitAdmissionBar(target); err != nil {
		t.Fatal("retry physical correction", err)
	}
	if err := store.CommitAdmissionBar(replayed); err != nil {
		t.Fatal("older compact replay", err)
	}
	got, err = store.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || len(got) != len(targets) || got[0].Revision != 1 || got[0].Volume != target.Volume {
		t.Fatal("physical target correction did not override compact base", err)
	}
	if err := os.WriteFile(path+".ref", raw[:len(raw)-1], 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1)); err == nil {
		t.Fatal("torn dependency reference silently accepted by warm range cache")
	}
	if err := store.CommitAdmissionBar(target); err == nil {
		t.Fatal("corrupt compact base acknowledged")
	}
}

func TestPermanentLiveOmissionPublishesProofBeforeAcknowledgement(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	store := New(filepath.Join(root, "storage"))
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
	if err := store.EnablePermanentDependencyOmission(day, map[string]bool{derivedFixtureID: true}, nil,
		pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); err != nil {
		t.Fatal(err)
	}
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) != 375 {
		t.Fatal("source fixture", err)
	}
	targets, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source[350:], candle.New("fixture"))
	if err != nil || incomplete != 0 || len(targets) != 5 {
		t.Fatal("target fixture", err)
	}
	// The first compact proof may include the header; subsequent proof
	// records should continue the same durable lane.
	for _, bar := range targets[:2] {
		if err := store.AppendBar(bar); err != nil {
			t.Fatal(err)
		}
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("parity-proven target was physically duplicated", err)
	}
	if store.VerifiedCanonicalOmissionStats().Omitted != 2 {
		t.Fatal("missing omission accounting")
	}
	got, err := store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != 2 || got[0] != fromBar(targets[0]).toBar() {
		t.Fatal("current reader did not resolve durable proof", err)
	}
	correction := targets[0]
	correction.Revision++
	correction.Corrected = true
	correction.Volume += 100
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(targets[2]); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || after.Size() != before.Size() || store.VerifiedCanonicalOmissionStats().Omitted != 3 {
		t.Fatal("physical correction prevented subsequent compact final", err)
	}
	// Restart: adopt the exact source and validate both target representations.
	store = New(store.root)
	fixedCurrentDay(store, day)
	if err := store.EnablePermanentDependencyOmission(day, map[string]bool{derivedFixtureID: true}, nil,
		pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(source[len(source)-1]); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(targets[3]); err != nil {
		t.Fatal(err)
	}
	after, err = os.Stat(path)
	if err != nil || after.Size() != before.Size() || store.VerifiedCanonicalOmissionStats().Omitted != 1 {
		t.Fatal("restart failed to resume compact mixed partition", err)
	}
	// A physical future revision advances the watermark; a lower overlapping
	// original must never be admitted as another compact dependency.
	future := targets[4]
	future.Revision++
	future.Corrected = true
	future.Volume += 200
	if err := store.AppendBar(future); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(targets[4]); err != nil {
		t.Fatal(err)
	}
	if store.VerifiedCanonicalOmissionStats().Omitted != 1 {
		t.Fatal("overlapping physical target was incorrectly compacted")
	}
	got, err = store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != 5 || got[0].Revision != correction.Revision ||
		got[0].Volume != correction.Volume || got[3] != fromBar(targets[3]).toBar() ||
		got[4].Revision != future.Revision || got[4].Volume != future.Volume {
		t.Fatal("mixed partition lost canonical revision or compact final", err)
	}
}

func TestMaterializeLiveReferencePreservesPhysicalCorrections(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	targets, _, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source, candle.New("fixture"))
	if err != nil || len(targets) < 2 {
		t.Fatal("fixture", err)
	}
	header, _ := json.Marshal(liveDependencyHeader{Schema: liveDependencySchema, Instrument: derivedFixtureID,
		Day: day.Format("2006-01-02"), Source: "1m", Target: "5m"})
	raw := append(header, '\n')
	for i, bar := range targets[:2] {
		proof, err := buildLiveDependency(bar, source[i*5:(i+1)*5])
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(proof)
		raw = append(raw, line...)
		raw = append(raw, '\n')
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".ref", raw, 0640); err != nil {
		t.Fatal(err)
	}
	corrected := targets[0]
	corrected.Revision++
	corrected.Corrected = true
	corrected.Volume += 100
	if err := store.AppendBar(corrected); err != nil {
		t.Fatal(err)
	}
	want, err := store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil {
		t.Fatal(err)
	}
	count, err := store.MaterializeLiveReference(derivedFixtureID, "5m", day)
	if err != nil || count != 1 {
		t.Fatalf("materialization: %d %v", count, err)
	}
	if _, err := os.Stat(path + ".ref"); !os.IsNotExist(err) {
		t.Fatal("live reference still active", err)
	}
	backup, err := os.ReadFile(path + ".ref.rollback")
	if err != nil || string(backup) != string(raw) {
		t.Fatal("original reference evidence lost", err)
	}
	got, err := New(root).LoadDay(derivedFixtureID, "5m", day)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("rollback physical parity failed: %v", err)
	}
}

type fixtureLiveInbox struct {
	mu   sync.Mutex
	bars []domain.Bar
}

func (f *fixtureLiveInbox) Admit(bar domain.Bar) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bars = append(f.bars, bar)
	return nil
}

func (f *fixtureLiveInbox) Pending() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bars)
}

func (f *fixtureLiveInbox) ReplayOneStrict(apply func(domain.Bar) error) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bars) == 0 {
		return false, nil
	}
	if err := apply(f.bars[0]); err != nil {
		return false, err
	}
	f.bars = f.bars[1:]
	return true, nil
}

func (*fixtureLiveInbox) VerifyCanonical() error { return nil }
func (*fixtureLiveInbox) Close() error           { return nil }

func TestCombinedLiveAdmissionAndCanonicalDependencyOmission(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	store := New(filepath.Join(root, "storage"))
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
	if err := store.EnablePermanentDependencyOmission(day, map[string]bool{derivedFixtureID: true}, nil,
		pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); err != nil {
		t.Fatal(err)
	}
	inbox := &fixtureLiveInbox{}
	if err := store.EnableLiveAdmission(inbox); err != nil {
		t.Fatal(err)
	}
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	targets, _, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source[365:], candle.New("fixture"))
	if err != nil || len(targets) != 2 {
		t.Fatal("fixture", err)
	}
	for _, target := range targets {
		if err := store.AppendBarAsync(target); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := store.CloseAsync(ctx); err != nil {
		t.Fatal(err)
	}
	if inbox.Pending() != 0 || store.VerifiedCanonicalOmissionStats().Omitted != 2 {
		t.Fatal("combined writer did not acknowledge compact finals")
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("combined writer duplicated compact finals")
	}
	reopened := New(store.root)
	got, err := reopened.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != len(targets) {
		t.Fatal("combined restart parity", err)
	}
}

func TestPermanentOmissionAdoptsVerifiedExistingSourceAndReference(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	openStore := func() *Store {
		store := New(filepath.Join(root, "storage"))
		store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
		if err := store.EnablePermanentDependencyOmission(day, map[string]bool{derivedFixtureID: true}, nil,
			pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := New(filepath.Join(root, "storage"))
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	targets, _, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source[365:], candle.New("fixture"))
	if err != nil || len(targets) != 2 {
		t.Fatal("fixture", err)
	}
	for _, target := range targets {
		store = openStore()
		// Replay the same source final after startup; stable existing source
		// can now prove both targets without requiring a fresh UTC day.
		if err := store.AppendBar(source[len(source)-1]); err != nil {
			t.Fatal(err)
		}
		if err := store.AppendBar(target); err != nil {
			t.Fatal(err)
		}
		if store.VerifiedCanonicalOmissionStats().Omitted != 1 {
			t.Fatal("verified existing lane did not resume")
		}
	}
	conflict := source[len(source)-1]
	conflict.Volume++
	if err := store.AppendBar(conflict); err == nil {
		t.Fatal("equal-revision source conflict accepted")
	}
	got, err := New(store.root).LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != 2 {
		t.Fatalf("resumed reference parity failed: %v", err)
	}
}

func TestHistoricalDependencySourceProtectedAfterOmissionDisabled(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	store := New(filepath.Join(root, "storage"))
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	targets, _, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source[:5], candle.New("fixture"))
	if err != nil || len(targets) != 1 {
		t.Fatal("target fixture", err)
	}
	proof, err := buildLiveDependency(targets[0], source[:5])
	if err != nil {
		t.Fatal(err)
	}
	header, err := json.Marshal(liveDependencyHeader{Schema: liveDependencySchema, Instrument: derivedFixtureID,
		Day: day.Format("2006-01-02"), Source: "1m", Target: "5m"})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".ref", append(append(append(header, '\n'), line...), '\n'), 0640); err != nil {
		t.Fatal(err)
	}
	// A copied or restored storage root may lack the original activation
	// marker. Existing dependency evidence must still protect revisions.
	if err := os.Remove(filepath.Join(config, "canonical-candles-permanent")); err != nil {
		t.Fatal(err)
	}
	store = New(store.root)
	if store.permanentHistory {
		t.Fatal("fixture unexpectedly has permanent history enabled")
	}
	store.cache.now = func() time.Time { return day.AddDate(0, 0, 1) }
	bad := source[0]
	bad.Volume++
	if err := store.AppendBar(bad); err == nil {
		t.Fatal("historical dependency source revision overwritten")
	}
	bad.Revision++
	bad.Corrected = true
	if err := store.AppendBar(bad); err != nil {
		t.Fatal("new historical source revision rejected", err)
	}
	// A repair batch can replay two distinct revisions of one timestamp.
	if err := store.AppendRecoveryBatch([]domain.Bar{source[0], bad}); err != nil {
		t.Fatal("valid mixed-revision repair rejected", err)
	}
	conflict := bad
	conflict.Volume++
	before, err := os.ReadFile(store.dayPath(derivedFixtureID, "1m", day))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendRecoveryBatch([]domain.Bar{source[0], conflict}); err == nil {
		t.Fatal("mixed-revision repair accepted a conflicting revision")
	}
	after, err := os.ReadFile(store.dayPath(derivedFixtureID, "1m", day))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected mixed-revision repair changed source", err)
	}
	got, err := store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != 1 || got[0] != fromBar(targets[0]).toBar() {
		t.Fatal("historical dependency was invalidated", err)
	}
}

func TestPermanentOmissionStartsAfterPhysicalPrefix(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store := New(filepath.Join(root, "storage"))
	fixedCurrentDay(store, day)
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) != 375 {
		t.Fatal("source fixture", err)
	}
	targets, incomplete, err := pipeline.ReconstructClosedIntraday(derivedFixtureID, "5m", source[350:], candle.New("fixture"))
	if err != nil || incomplete != 0 || len(targets) != 5 {
		t.Fatal("target fixture", err)
	}
	prefix := targets[0]
	prefix.Revision++
	prefix.Corrected = true
	prefix.Volume += 100
	if err := store.AppendBar(prefix); err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(derivedFixtureID, "5m", day)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnablePermanentDependencyOmission(day, map[string]bool{derivedFixtureID: true}, nil,
		pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); err != nil {
		t.Fatal(err)
	}
	// Adopt the existing canonical source under the permanent migration gate.
	if err := store.AppendBar(source[len(source)-1]); err != nil {
		t.Fatal(err)
	}
	for _, target := range targets[1:3] {
		if err := store.AppendBar(target); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(before, after) || store.VerifiedCanonicalOmissionStats().Omitted != 2 {
		t.Fatal("physical prefix prevented compact suffix or was modified", err)
	}
	store = New(store.root)
	fixedCurrentDay(store, day)
	if err := store.EnablePermanentDependencyOmission(day, map[string]bool{derivedFixtureID: true}, nil,
		pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(source[len(source)-1]); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(targets[3]); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendBar(targets[0]); err != nil {
		t.Fatal(err)
	}
	if store.VerifiedCanonicalOmissionStats().Omitted != 1 {
		t.Fatal("overlapping prefix was omitted or suffix was not resumed")
	}
	got, err := store.LoadDay(derivedFixtureID, "5m", day)
	if err != nil || len(got) != 4 || got[0].Revision != prefix.Revision || got[0].Volume != prefix.Volume ||
		got[3] != fromBar(targets[3]).toBar() {
		t.Fatalf("mixed day parity failed: %v", err)
	}
}

func TestReadHistoryReferenceSizeAndSchemaLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "day.ref")
	livePrefix := []byte(`{"schema":"` + liveDependencySchema + `",`)
	largeLive := append(append([]byte{}, livePrefix...), bytes.Repeat([]byte("x"), maxRetiredReferenceBytes)...)
	for _, tc := range []struct {
		name string
		raw  []byte
		ok   bool
	}{
		{"empty", nil, true},
		{"small", []byte("{}\n"), true},
		{"archive-limit", bytes.Repeat([]byte("x"), maxRetiredReferenceBytes), true},
		{"archive-over-limit", bytes.Repeat([]byte("x"), maxRetiredReferenceBytes+1), false},
		{"live-over-archive-limit", largeLive, true},
		{"over-live-limit", bytes.Repeat([]byte("x"), maxLiveDependencyBytes+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.raw, 0640); err != nil {
				t.Fatal(err)
			}
			got, err := readHistoryReference(path)
			if tc.ok {
				if err != nil || !bytes.Equal(got, tc.raw) {
					t.Fatalf("read mismatch: got %d bytes, want %d, error %v", len(got), len(tc.raw), err)
				}
			} else if err == nil {
				t.Fatal("unsafe reference accepted")
			}
		})
	}
}
