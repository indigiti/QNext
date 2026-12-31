package stream

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/research"
)

func TestSynPlusCheckpointSuffixAndCorruptionFallback(t *testing.T) {
	root := t.TempDir()
	id := "QNEXT:NIFTY-SYN+"
	frames := []string{"1s", "5s", "10s", "15s", "45s", "1m", "5m", "1D"}
	at := time.Date(2026, 12, 8, 3, 45, 0, 0, time.UTC)
	journal := filepath.Join(root, "research/synthetic/1s/2026/12/2026-12-08.jsonl")
	if err := os.MkdirAll(filepath.Dir(journal), 0750); err != nil {
		t.Fatal(err)
	}
	appendRows := func(from, to int) {
		t.Helper()
		f, err := os.OpenFile(journal, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640)
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(f)
		for i := from; i < to; i++ {
			row := research.SynPlusSnapshot{Schema: research.SynPlusSnapshotSchema, InstrumentID: id,
				Version: "test", Expiry: "2026-12-08", Quality: "GOOD",
				SnapshotAtMS: at.Add(time.Duration(i) * time.Second).UnixMilli(), Value: 25000 + float64(i%17)}
			if err := enc.Encode(row); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	appendRows(0, 75)
	first, err := recoverPriceReplay(root, id, frames, at.Add(75*time.Second), 0, "fixture-v1")
	if err != nil || first.used || len(first.checkpoint) == 0 {
		t.Fatalf("checkpoint capture: %v", err)
	}
	path := checkpointPath(root, id)
	if err := savePriceCheckpoint(path, first.checkpoint); err != nil {
		t.Fatal(err)
	}
	appendRows(75, 125)
	through := at.Add(125 * time.Second)
	resumed, err := recoverPriceReplay(root, id, frames, through, 0, "fixture-v1")
	if err != nil || !resumed.used {
		t.Fatalf("checkpoint not resumed: %v", err)
	}
	// Periodic refresh uses the same private replay and atomic save path.
	if err := refreshPriceCheckpoint(root, id, frames, through, "fixture-v1"); err != nil {
		t.Fatal(err)
	}
	unchanged, err := recoverPriceReplay(root, id, frames, through, 0, "fixture-v1")
	if err != nil || !unchanged.used || !unchanged.unchanged || len(unchanged.checkpoint) != 0 {
		t.Fatalf("unchanged checkpoint must avoid a redundant write: %v", err)
	}
	full, err := recoverPriceReplay(root, id, frames, through, 0, "")
	if err != nil || resumed.count != full.count || resumed.sequence != full.sequence ||
		!resumed.lastPrice.Equal(full.lastPrice) || !reflect.DeepEqual(resumed.replayed, full.replayed) {
		t.Fatalf("checkpoint price history differs from full replay: %v", err)
	}
	a, err := resumed.canonical.MarshalPriceRecoveryState(id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := full.canonical.MarshalPriceRecoveryState(id)
	if err != nil || string(a) != string(b) {
		t.Fatalf("checkpoint recurrence differs: %v", err)
	}
	// A later checkpoint must never seed a replay with an earlier cutoff.
	earlier := at.Add(74 * time.Second)
	backward, err := recoverPriceReplay(root, id, frames, earlier, 0, "fixture-v1")
	if err != nil || backward.used || backward.count != 75 {
		t.Fatalf("future checkpoint not discarded: used=%v count=%d err=%v", backward.used, backward.count, err)
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	fallback, err := recoverPriceReplay(root, id, frames, through, 0, "fixture-v1")
	if err != nil || fallback.used || !reflect.DeepEqual(fallback.replayed, full.replayed) {
		t.Fatalf("corrupt checkpoint did not use authoritative replay: %v", err)
	}
}

func TestCheckpointReleaseRevision(t *testing.T) {
	original := checkpointBuildRevision
	t.Cleanup(func() { checkpointBuildRevision = original })
	checkpointBuildRevision = "0123456789abcdef0123456789abcdef01234567"
	if got := checkpointVersion(); got != "QNEXT.SYNPLUS.PRICE.CHECKPOINT/1:"+checkpointBuildRevision {
		t.Fatalf("release provenance ignored: %q", got)
	}
	checkpointBuildRevision = "invalid"
	if got := checkpointVersion(); got != "" {
		t.Fatalf("invalid provenance accepted: %q", got)
	}
}
