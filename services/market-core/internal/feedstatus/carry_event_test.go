package feedstatus

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestCarryRequiresFreshExchangeEvent(t *testing.T) {
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		event time.Time
		want  bool
	}{
		{"fresh", now.Add(-time.Second), true},
		{"stale replay", now.Add(-time.Minute), false},
		{"future event", now.Add(time.Second), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker := New()
			tick := domain.Tick{InstrumentID: "OKX:XAU-USDT-SWAP", Provider: "okx", Price: 4000, EventTime: tc.event, ReceivedTime: now, Quality: domain.QualityGood}
			tracker.Observe(tick)
			if got := tracker.HealthyForCarry(tick.InstrumentID, now); got != tc.want {
				t.Fatalf("carry=%v want=%v", got, tc.want)
			}
		})
	}
}
