package history

import (
	"context"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestCanonicalWriteAuditCountsAllDurableEntryPoints(t *testing.T) {
	store := New(t.TempDir())
	store.EnableCanonicalWriteAudit()
	at := time.Now().UTC().Truncate(time.Minute)
	bar := domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "1m", OpenTime: at, CloseTime: at.Add(time.Minute),
		Open: 100, High: 102, Low: 99, Close: 101, Final: true, Quality: domain.QualityGood}
	if err := store.AppendBar(bar); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendRecoveryBatch([]domain.Bar{bar, bar}); err != nil {
		t.Fatal(err)
	}
	derived := bar
	derived.Timeframe = "5m"
	if err := store.AppendBarAsync(derived); err != nil {
		t.Fatal(err)
	}
	derived.Revision = 1
	derived.Corrected = true
	if err := store.AppendBarAsync(derived); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := store.CloseAsync(ctx); err != nil {
		t.Fatal(err)
	}
	bad := derived
	bad.Final = false
	if err := store.AppendBar(bad); err == nil {
		t.Fatal("invalid record accepted")
	}
	stats := store.CanonicalWriteAudit()
	if stats["canonical"].Records != 3 || stats["derived_candidate"].Records != 1 || stats["protected_derived"].Records != 1 {
		t.Fatalf("wrong durable write classification: %+v", stats)
	}
	for _, key := range []string{"canonical", "derived_candidate", "protected_derived"} {
		if stats[key].Bytes == 0 {
			t.Fatalf("missing encoded byte count: %s", key)
		}
	}
}
