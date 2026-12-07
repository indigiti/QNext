package volumeledger

import (
	"bufio"
	"io"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestLedgerSnapshotExcludesSubsequentAppend(t *testing.T) {
	ledger := New(t.TempDir())
	at := time.Unix(1700000000, 0).UTC()
	source := domain.Tick{InstrumentID: "source", Provider: "upstox", EventTime: at, Quantity: 5}
	routed := source
	routed.InstrumentID = "target"
	routed.Provider = "upstox-futures-proxy"
	if err := ledger.Record(source, routed); err != nil {
		t.Fatal(err)
	}
	files, err := ledger.snapshotFiles("target", at, at.Add(time.Minute))
	if err != nil || len(files) != 1 {
		t.Fatalf("snapshot files=%d err=%v", len(files), err)
	}
	defer files[0].file.Close()
	source.EventTime = at.Add(time.Second)
	routed.EventTime = source.EventTime
	if err := ledger.Record(source, routed); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(io.NewSectionReader(files[0].file, 0, files[0].size))
	count := 0
	for scanner.Scan() {
		count++
	}
	if count != 1 || scanner.Err() != nil {
		t.Fatalf("snapshot changed after append: count=%d err=%v", count, scanner.Err())
	}
	entries, err := ledger.Read("target", at, at.Add(time.Minute))
	if err != nil || len(entries) != 2 {
		t.Fatalf("new read should see both durable records: len=%d err=%v", len(entries), err)
	}
}
