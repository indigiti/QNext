package research

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplayRejectsPastObservationAfterFutureCutoff(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 9, 28, 4, 0, 0, 0, time.UTC)
	id := "QNEXT:NIFTY-SYN+"
	path := filepath.Join(root, "research", "synthetic", "1s", "2026", "09", "2026-09-28.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	encoder := json.NewEncoder(file)
	for _, delta := range []time.Duration{0, 3 * time.Second, time.Second} {
		if err := encoder.Encode(SynPlusSnapshot{
			Schema: SynPlusSnapshotSchema, InstrumentID: id, SnapshotAtMS: at.Add(delta).UnixMilli(),
			Quality: "GOOD", Value: 25000,
		}); err != nil {
			file.Close()
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = ReadSynPlusDay(root, id, at.Add(2*time.Second))
	if err == nil || !strings.Contains(err.Error(), "after cutoff") {
		t.Fatalf("expected out-of-order recovery rejection, got %v", err)
	}
}
