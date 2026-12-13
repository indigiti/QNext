package history

import (
	"os"
	"testing"
	"time"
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
