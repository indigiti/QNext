package pipeline

import (
	"testing"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
)

func TestTickJumpRecordsMissingCanonicalBuckets(t *testing.T) {
	p, err := New(candle.New("test"), nil, []string{"5s", "15s"})
	if err != nil {
		t.Fatal(err)
	}
	first := pipelineTick("2026-09-24T03:45:00Z", 100, 1)
	next := pipelineTick("2026-09-24T03:45:15Z", 103, 2)
	if _, err := p.ApplyTick(first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ApplyTick(next); err != nil {
		t.Fatal(err)
	}
	if got := p.SubminuteSnapshot().Integrity.Counts[IntegrityMissing]; got != 2 {
		t.Fatalf("expected two skipped buckets, got %d", got)
	}
	late := pipelineTick("2026-09-24T03:45:05Z", 101, 3)
	if _, err := p.ApplyTick(late); err != nil {
		t.Fatal(err)
	}
	if got := p.lastTicks[next.InstrumentID]; !got.EventTime.Equal(next.EventTime) {
		t.Fatalf("late tick rewound clock cursor: %+v", got)
	}
	if got := p.SubminuteSnapshot().Integrity.Counts[IntegrityMissing]; got != 2 {
		t.Fatalf("late tick changed missing count: %d", got)
	}
}
