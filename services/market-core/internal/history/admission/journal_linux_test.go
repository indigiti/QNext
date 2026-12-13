//go:build linux

package admission

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
)

func fixture(revision uint32) domain.Bar {
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	return domain.Bar{
		InstrumentID: "QNEXT:NIFTY-SYN+", Timeframe: "5s",
		OpenTime: at, CloseTime: at.Add(5 * time.Second),
		Open: 25100, High: 25110, Low: 25090, Close: 25101 + float64(revision),
		Volume: 44, VolumeSource: "fixture", VolumeStatus: "KNOWN",
		Final: true, Revision: revision, AuthorityProvider: "fixture",
		Quality: domain.QualityGood, SyntheticVersion: "fixture",
		SourceSequence: uint64(revision) + 10,
	}
}

func openFixture(t *testing.T, root, canonical string, cap int) *Journal {
	t.Helper()
	j, err := openJournal(root, canonical, cap, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

func TestAdmissionRequiresSeparateDeviceAndOwner(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	if j, err := Open(root, canonical, 2); err == nil {
		_ = j.Close()
		t.Fatal("same-device journal admitted")
	}
	if _, err := openJournal(root, root, 2, true); err == nil {
		t.Fatal("overlapping journal admitted")
	}
	_ = openFixture(t, root, canonical, 2)
	if j, err := openJournal(root, canonical, 2, true); !errors.Is(err, ErrBusy) {
		if j != nil {
			_ = j.Close()
		}
		t.Fatalf("second owner must fail: %v", err)
	}
}

func TestAdmissionOrderedReplayAndCapacity(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	j := openFixture(t, root, canonical, 2)
	for _, r := range []uint32{1, 2} {
		if err := j.Admit(fixture(r)); err != nil {
			t.Fatal(err)
		}
	}
	if err := j.Admit(fixture(3)); !errors.Is(err, ErrFull) {
		t.Fatalf("capacity must reject, not drop: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j = openFixture(t, root, canonical, 2)
	fault := errors.New("canonical disk unavailable")
	if ok, err := j.ReplayOne(func(domain.Bar) error { return fault }); ok || !errors.Is(err, fault) || j.Pending() != 2 {
		t.Fatalf("failed canonical commit changed pending records: %v %v", ok, err)
	}
	for _, r := range []uint32{1, 2} {
		ok, err := j.ReplayOne(func(bar domain.Bar) error {
			if bar != fixture(r) {
				return fmt.Errorf("bar parity failed: %+v", bar)
			}
			return nil
		})
		if !ok || err != nil {
			t.Fatalf("replay failed: %v %v", ok, err)
		}
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if j = openFixture(t, root, canonical, 2); j.Pending() != 0 {
		t.Fatal("durably acknowledged records returned")
	}
}

func TestAdmissionAbruptExitChild(t *testing.T) {
	root := os.Getenv("QNEXT_ADMISSION_TEST_ROOT")
	if root == "" {
		return
	}
	j, err := openJournal(root, os.Getenv("QNEXT_ADMISSION_TEST_CANONICAL"), 4, true)
	if err != nil || j.Admit(fixture(1)) != nil || j.Admit(fixture(2)) != nil {
		os.Exit(26)
	}
	os.Exit(27) // no Close, no canonical write
}

func TestAdmissionRecoversAcknowledgedBarsAfterAbruptExit(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAdmissionAbruptExitChild$")
	cmd.Env = append(os.Environ(), "QNEXT_ADMISSION_TEST_ROOT="+root, "QNEXT_ADMISSION_TEST_CANONICAL="+canonical)
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 27 {
		t.Fatalf("crash fixture did not complete durable admission: %v", err)
	}
	j := openFixture(t, root, canonical, 4)
	if j.Pending() != 2 {
		t.Fatalf("restart lost admitted records: %d", j.Pending())
	}
	for _, r := range []uint32{1, 2} {
		ok, err := j.ReplayOne(func(bar domain.Bar) error {
			if bar != fixture(r) {
				return fmt.Errorf("restart changed bar: %+v", bar)
			}
			return nil
		})
		if !ok || err != nil {
			t.Fatalf("restart replay failed: %v %v", ok, err)
		}
	}
}

func TestAdmissionCorruptRecordFailsClosed(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	j := openFixture(t, root, canonical, 2)
	if err := j.Admit(fixture(1)); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, filename(1))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte("25102"), []byte("25103"), 1)
	if bytes.Equal(data, changed) {
		t.Fatal("corruption fixture did not modify payload")
	}
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if j, err := openJournal(root, canonical, 2, true); err == nil {
		_ = j.Close()
		t.Fatal("corrupt record accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, changed) {
		t.Fatalf("corruption evidence changed: %v", err)
	}
}

func TestAdmissionRejectsFormingAndInterruptedPublication(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	j := openFixture(t, root, canonical, 2)
	bar := fixture(1)
	bar.Final = false
	if err := j.Admit(bar); err == nil || j.Pending() != 0 {
		t.Fatal("forming record admitted")
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".pending-interrupted")
	if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if j, err := openJournal(root, canonical, 2, true); err == nil {
		_ = j.Close()
		t.Fatal("interrupted publication should require inspection")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "partial" {
		t.Fatal("interrupted publication evidence lost")
	}
}

// Exercise the production durable commit contract in the crash fixtures.
func commitFixture(root string, bar domain.Bar) error {
	return history.New(root).CommitAdmissionBar(bar)
}

func TestAdmissionCrashAfterCanonicalApplyChild(t *testing.T) {
	root := os.Getenv("QNEXT_ADMISSION_APPLY_ROOT")
	if root == "" {
		return
	}
	canonical := os.Getenv("QNEXT_ADMISSION_APPLY_CANONICAL")
	j, err := openJournal(root, canonical, 4, true)
	if err != nil {
		os.Exit(28)
	}
	_, _ = j.ReplayOne(func(bar domain.Bar) error {
		if err := commitFixture(canonical, bar); err != nil {
			os.Exit(29)
		}
		os.Exit(30) // canonical file and dirs synced, journal still pending
		return nil
	})
	os.Exit(31)
}

func TestAdmissionCanonicalReplayAfterUnacknowledgedCommit(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	j := openFixture(t, root, canonical, 4)
	for _, r := range []uint32{1, 2} {
		if err := j.Admit(fixture(r)); err != nil {
			t.Fatal(err)
		}
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAdmissionCrashAfterCanonicalApplyChild$")
	cmd.Env = append(os.Environ(), "QNEXT_ADMISSION_APPLY_ROOT="+root, "QNEXT_ADMISSION_APPLY_CANONICAL="+canonical)
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 30 {
		t.Fatalf("post-commit crash fixture failed: %v", err)
	}
	first := fixture(1)
	bars, err := history.New(canonical).LoadDay(first.InstrumentID, first.Timeframe, first.OpenTime)
	if err != nil || len(bars) != 1 || bars[0].Revision != 1 {
		t.Fatalf("canonical first commit not recovered: %+v %v", bars, err)
	}
	j = openFixture(t, root, canonical, 4)
	if j.Pending() != 2 {
		t.Fatal("unacknowledged canonical record disappeared from journal")
	}
	for i := 0; i < 2; i++ {
		ok, err := j.ReplayOne(func(bar domain.Bar) error { return commitFixture(canonical, bar) })
		if !ok || err != nil {
			t.Fatalf("canonical replay failed: %v %v", ok, err)
		}
	}
	want := fixture(2)
	bars, err = history.New(canonical).LoadDay(want.InstrumentID, want.Timeframe, want.OpenTime)
	if err != nil || len(bars) != 1 || bars[0].Revision != want.Revision ||
		bars[0].Open != want.Open || bars[0].High != want.High || bars[0].Low != want.Low ||
		bars[0].Close != want.Close || bars[0].Volume != want.Volume ||
		bars[0].VolumeSource != want.VolumeSource || bars[0].VolumeStatus != want.VolumeStatus ||
		bars[0].SourceSequence != want.SourceSequence || !bars[0].Final {
		t.Fatalf("latest canonical OHLCV/revision parity failed: %+v %v", bars, err)
	}
	if j.Pending() != 0 {
		t.Fatal("acknowledged records remained pending")
	}
}

func BenchmarkAdmissionDurableRoundTrip(b *testing.B) {
	j, err := openJournal(b.TempDir(), b.TempDir(), 2, true)
	if err != nil {
		b.Fatal(err)
	}
	defer j.Close()
	bar := fixture(1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := j.Admit(bar); err != nil {
			b.Fatal(err)
		}
		if ok, err := j.ReplayOne(func(domain.Bar) error { return nil }); !ok || err != nil {
			b.Fatalf("round trip: %v %v", ok, err)
		}
	}
}

func TestAdmissionRemainsAvailableDuringBlockedPrimaryCommit(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	j := openFixture(t, root, canonical, 2)
	if err := j.Admit(fixture(1)); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	replayed := make(chan error, 1)
	go func() {
		_, err := j.ReplayOne(func(domain.Bar) error {
			close(entered)
			<-release
			return errors.New("primary disk unavailable")
		})
		replayed <- err
	}()
	<-entered
	admitted := make(chan error, 1)
	go func() { admitted <- j.Admit(fixture(2)) }()
	select {
	case err := <-admitted:
		if err != nil {
			close(release)
			<-replayed
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		<-replayed
		<-admitted
		t.Fatal("primary disk blocked independent admission")
	}
	if err := j.Admit(fixture(3)); !errors.Is(err, ErrFull) {
		close(release)
		<-replayed
		t.Fatalf("capacity must fail closed while primary is blocked: %v", err)
	}
	close(release)
	if err := <-replayed; err == nil || j.Pending() != 2 {
		t.Fatalf("failed commit lost records: %v pending=%d", err, j.Pending())
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j = openFixture(t, root, canonical, 2)
	for _, revision := range []uint32{1, 2} {
		ok, err := j.ReplayOne(func(bar domain.Bar) error {
			if bar != fixture(revision) {
				return fmt.Errorf("recovered record differs: %+v", bar)
			}
			return nil
		})
		if !ok || err != nil {
			t.Fatalf("replay after device recovery: %v %v", ok, err)
		}
	}
}

func TestStrictAdmissionReplayNeverImplicitlyExpires(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	t.Setenv("QNEXT_ONLINE_RETENTION_V1", "0")
	j := openFixture(t, root, canonical, 2)
	bar := fixture(1)
	bar.OpenTime = time.Now().UTC().AddDate(0, 0, -90).Truncate(5 * time.Second)
	bar.CloseTime = bar.OpenTime.Add(5 * time.Second)
	if err := j.Admit(bar); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QNEXT_ONLINE_RETENTION_V1", "1")
	held := errors.New("expired record requires operator review")
	ok, err := j.ReplayOneStrict(func(got domain.Bar) error {
		if got.Key() != bar.Key() {
			t.Fatal("wrong replay record")
		}
		return held
	})
	if ok || !errors.Is(err, held) || j.Pending() != 1 {
		t.Fatalf("strict replay discarded historical record: %v %v", ok, err)
	}
}

func TestAdmissionBindingRejectsWrongCanonicalRootAndMissingMount(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	j := openFixture(t, root, canonical, 4)
	if err := j.Admit(fixture(1)); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if wrong, err := openJournal(root, t.TempDir(), 4, true); err == nil {
		_ = wrong.Close()
		t.Fatal("journal accepted a different canonical destination")
	}
	j = openFixture(t, root, canonical, 4)
	moved := canonical + "-moved"
	if err := os.Rename(canonical, moved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(moved); err == nil {
			_ = os.Remove(canonical)
			_ = os.Rename(moved, canonical)
		}
	}()
	if err := os.Mkdir(canonical, 0750); err != nil {
		t.Fatal(err)
	}
	if err := j.Admit(fixture(2)); err != nil {
		t.Fatal("primary mount loss prevented independent admission", err)
	}
	called := false
	ok, err := j.ReplayOneStrict(func(domain.Bar) error {
		called = true
		return nil
	})
	if ok || err == nil || called || j.Pending() != 2 {
		t.Fatal("changed primary mount acknowledged journal data")
	}
	if err := os.Remove(canonical); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, canonical); err != nil {
		t.Fatal(err)
	}
	if ok, err := j.ReplayOneStrict(func(domain.Bar) error { return nil }); !ok || err != nil {
		t.Fatalf("restored primary mount did not recover: %v %v", ok, err)
	}
}

func TestUnboundLegacyAdmissionPreservesPendingData(t *testing.T) {
	root, canonical := t.TempDir(), t.TempDir()
	raw, err := encode(1, fixture(1))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, filename(1))
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if j, err := openJournal(root, canonical, 4, true); err == nil {
		_ = j.Close()
		t.Fatal("legacy pending journal bound without evidence")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("legacy recovery data changed")
	}
}

func TestLiveAsyncAdmissionSurvivesPrimaryUnavailableAndRestart(t *testing.T) {
	private := t.TempDir()
	canonical := filepath.Join(private, "storage")
	if err := os.Mkdir(canonical, 0750); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(private, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	j := openFixture(t, root, canonical, 4)
	// A pending crash record must be replayed before live admission opens.
	if err := j.Admit(fixture(1)); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j = openFixture(t, root, canonical, 4)
	store := history.New(canonical)
	if err := store.EnableLiveAdmission(j); err != nil || j.Pending() != 0 {
		t.Fatal("startup replay", err)
	}
	moved := canonical + "-offline"
	if err := os.Rename(canonical, moved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(moved); err == nil {
			_ = os.Rename(moved, canonical)
		}
	}()
	for _, rev := range []uint32{2, 3} {
		if err := store.AppendBarAsync(fixture(rev)); err != nil {
			t.Fatal("independent admission during outage", err)
		}
	}
	if j.Pending() != 2 {
		t.Fatal("accepted records lost")
	}
	if err := os.Rename(moved, canonical); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := store.CloseAsync(ctx); err != nil {
		t.Fatal(err)
	}
	j = openFixture(t, root, canonical, 4)
	if j.Pending() != 0 {
		t.Fatal("durable replay did not drain")
	}
	bars, err := history.New(canonical).LoadDay(fixture(1).InstrumentID, fixture(1).Timeframe, fixture(1).OpenTime)
	if err != nil || len(bars) != 1 || bars[0].Revision != 3 {
		t.Fatalf("latest correction missing: %v %v", bars, err)
	}
}
