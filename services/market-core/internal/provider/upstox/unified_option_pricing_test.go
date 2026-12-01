package upstox

import (
	"testing"
	"time"
)

func TestUnifiedOptionFairPricePolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		quote Quote
		want float64
		source string
	}{
		{"micro", Quote{BidP:100, AskP:102, BidQ:30, AskQ:10}, 101.5, "MICROPRICE"},
		{"one sided", Quote{BidP:100, AskP:102, BidQ:30}, 101, "MID"},
		{"crossed", Quote{BidP:102, AskP:100, BidQ:30, AskQ:10}, 99, "LTP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ltpc := &LTPC{LTP:99, LTT:"1790823600000"}
			state := MarketState{LTPC:ltpc, Depth:[]Quote{tc.quote}}
			price, source, ok := OptionFairPrice(state)
			if !ok || price != tc.want || source != tc.source {
				t.Fatalf("fair price = %v %s %v", price, source, ok)
			}
			n, err := NewNormalizer(testOptionRegistry(t))
			if err != nil { t.Fatal(err) }
			at := time.Date(2026,10,1,3,0,1,0,time.UTC)
			ticks, err := n.NormalizeEnvelope(DecodedEnvelope{Type:"live_feed", CurrentTS:formatMillis(at), Feeds:map[string]Feed{
				"NSE_FO|NIFTY22600CE": {LTPC:ltpc, FullFeed:&state},
			}}, at.Add(time.Millisecond), func() uint64 {return 1})
			if err != nil { t.Fatal(err) }
			if len(ticks) != 1 || ticks[0].Price != tc.want || ticks[0].OptionLTP != 99 || ticks[0].OptionPriceSource != tc.source {
				t.Fatalf("normalized tick = %+v", ticks)
			}
		})
	}
}

func TestUnifiedOptionFairPriceMissing(t *testing.T) {
	if price, source, ok := OptionFairPrice(MarketState{}); ok || price != 0 || source != "" {
		t.Fatalf("missing price = %v %s %v", price, source, ok)
	}
}
