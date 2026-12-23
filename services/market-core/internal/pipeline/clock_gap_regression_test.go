package pipeline

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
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

func TestUnhealthyClockDoesNotReopenOrRepeatFinal(t *testing.T) {
	p, err := New(candle.New("test"), nil, []string{"5s"})
	if err != nil {
		t.Fatal(err)
	}
	first := pipelineTick("2026-09-24T03:45:00Z", 100, 1)
	if _, err := p.ApplyTick(first); err != nil {
		t.Fatal(err)
	}
	unhealthy := func(string, domain.Tick, time.Time) bool { return false }
	if _, err := p.AdvanceClock(first.EventTime.Add(5*time.Second), unhealthy); err != nil {
		t.Fatal(err)
	}
	late := pipelineTick("2026-09-24T03:45:02Z", 101, 2)
	if bars, err := p.ApplyTick(late); err != nil || len(bars) != 0 {
		t.Fatalf("closed bucket reopened: %+v, %v", bars, err)
	}
	next := pipelineTick("2026-09-24T03:45:10Z", 102, 3)
	if _, err := p.ApplyTick(next); err != nil {
		t.Fatal(err)
	}
	stats := p.SubminuteSnapshot()
	if stats.FiveSecondFinals != 1 || stats.Integrity.Counts[IntegrityMissing] != 1 {
		t.Fatalf("unexpected final or missing count: %+v", stats)
	}
}
