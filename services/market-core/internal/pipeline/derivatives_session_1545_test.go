package pipeline

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestDecemberSourceExpiryFinalizesWithoutCarry(t *testing.T) {
	for _, tc := range []struct {
		expiry string
		close  string
	}{
		{"2026-12-08", "2026-12-08T15:30:00+05:30"},
		{"2026-12-15", "2026-12-08T15:45:00+05:30"},
	} {
		p, err := New(candle.New("dec-session"), nil, []string{"5s", "15s", "30s", "1m", "5m"})
		if err != nil {
			t.Fatal(err)
		}
		end, _ := time.Parse(time.RFC3339, tc.close)
		id := "QNEXT:NIFTY-SYN"
		for at := end.Add(-5 * time.Minute); at.Before(end); at = at.Add(5 * time.Second) {
			_, err := p.ApplyTick(domain.Tick{InstrumentID: id, Provider: "test", Price: 25000, EventTime: at, Quality: domain.QualityGood, SourceExpiry: tc.expiry})
			if err != nil {
				t.Fatal(err)
			}
		}
		bars, err := p.AdvanceClock(end, func(string, domain.Tick, time.Time) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		finals := map[string]bool{}
		for _, bar := range bars {
			if !bar.OpenTime.Before(end) {
				t.Fatalf("phantom bar at close: %+v", bar)
			}
			if bar.Final && bar.CloseTime.Equal(end) {
				finals[bar.Timeframe] = true
			}
		}
		for _, tf := range []string{"5s", "15s", "30s", "1m", "5m"} {
			if !finals[tf] {
				t.Fatalf("%s: missing %s final at %s", tc.expiry, tf, tc.close)
			}
		}
		bars, err = p.ApplyTick(domain.Tick{InstrumentID: id, Provider: "test", Price: 25001, EventTime: end, Quality: domain.QualityGood, SourceExpiry: tc.expiry})
		if err != nil || len(bars) != 0 {
			t.Fatalf("post-close tick accepted: %+v %v", bars, err)
		}
	}
}
