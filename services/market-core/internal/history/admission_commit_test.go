package history

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestCommitAdmissionBarIdempotentAndRevisionSafe(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	at := time.Date(2026, 12, 10, 3, 45, 0, 0, time.UTC)
	bar := testBar(at, 25100, 1)
	if err := store.CommitAdmissionBar(bar); err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(bar.InstrumentID, bar.Timeframe, at)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Reopen to simulate a crash after disk commit but before acknowledgement.
	store = New(root)
	if err := store.CommitAdmissionBar(bar); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("idempotent recovery appended duplicate: %v", err)
	}
	conflict := bar
	conflict.Close++
	if err := store.CommitAdmissionBar(conflict); err == nil {
		t.Fatal("conflicting equal-revision record accepted")
	}
	corrected := bar
	corrected.Revision++
	corrected.Volume++
	if err := store.CommitAdmissionBar(corrected); err != nil {
		t.Fatal(err)
	}
	if err := store.CommitAdmissionBar(bar); err != nil {
		t.Fatal(err)
	}
	got, err := New(root).LoadDay(bar.InstrumentID, bar.Timeframe, at)
	if err != nil || len(got) != 1 || got[0].Revision != corrected.Revision || got[0].Volume != corrected.Volume {
		t.Fatalf("newer correction lost during replay: %+v %v", got, err)
	}
}

func TestAdmissionWatermarksKeepHotPartitionsAtCapacity(t *testing.T) {
	store := New(t.TempDir())
	store.admission = &fixtureLiveInbox{}
	store.admissionWatermarks = make(map[string]admissionWatermark)
	at := time.Now().UTC().Truncate(30 * time.Second)
	bar := testBar(at, 100, 1)
	if err := store.CommitAdmissionBar(bar); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 255; i++ {
		store.admissionWatermarks[fmt.Sprint(i)] = admissionWatermark{}
	}
	if err := store.CommitAdmissionBar(bar); err != nil {
		t.Fatal(err)
	}
	if len(store.admissionWatermarks) != 256 {
		t.Fatal("updating an existing partition evicted hot watermarks")
	}
	bar.InstrumentID = "QNEXT:OTHER"
	if err := store.CommitAdmissionBar(bar); err != nil {
		t.Fatal(err)
	}
	if len(store.admissionWatermarks) != 256 {
		t.Fatal("new partition did not preserve bounded cache")
	}
}

func TestStartupAdmissionReusesVerifiedWatermarksAndRetainsConflict(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "canonical-candles-permanent"), []byte("PERMANENT CANONICAL HISTORY/1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	storage := filepath.Join(root, "storage")
	if err := os.Mkdir(storage, 0750); err != nil {
		t.Fatal(err)
	}
	store := New(storage)
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(4 * time.Hour)
	first := testBar(at, 100, 0)
	next := testBar(at.Add(30*time.Second), 101, 0)
	conflict := first
	conflict.Close++
	inbox := &fixtureLiveInbox{bars: []domain.Bar{first, next, conflict}}
	if err := store.EnableLiveAdmission(inbox); err == nil {
		t.Fatal("startup acknowledged conflicting replay")
	}
	if inbox.Pending() != 1 || store.admission != nil || store.admissionWatermarks != nil {
		t.Fatal("failed startup did not retain conflict or clear temporary authority")
	}
	// Reopen and retry with the exact already-committed record and a new
	// chronological final. The verified high watermark survives activation.
	last := testBar(at.Add(time.Minute), 102, 0)
	store = New(storage)
	inbox = &fixtureLiveInbox{bars: []domain.Bar{first, next, last}}
	if err := store.EnableLiveAdmission(inbox); err != nil {
		t.Fatal(err)
	}
	path := store.dayPath(last.InstrumentID, last.Timeframe, last.OpenTime)
	if inbox.Pending() != 0 || !store.admissionWatermarks[path].high.Equal(last.OpenTime) {
		t.Fatal("startup did not preserve verified partition watermark")
	}
	got, err := New(storage).LoadDay(last.InstrumentID, last.Timeframe, last.OpenTime)
	if err != nil || len(got) != 3 {
		t.Fatalf("startup replay lost or duplicated finals: %d %v", len(got), err)
	}
}
