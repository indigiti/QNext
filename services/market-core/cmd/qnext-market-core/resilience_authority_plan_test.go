package main

import (
	"testing"

	"github.com/indigiti/QNext/services/market-core/internal/marketconfig"
	"github.com/indigiti/QNext/services/market-core/internal/provider/dhan"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
	"github.com/indigiti/QNext/services/market-core/internal/resilience"
)

func TestResilienceAuthorityPlanKeepsUnmappedPrimaryMarkets(t *testing.T) {
	market := marketconfig.Config{
		Markets: []marketconfig.MarketConfig{
			{Symbol: "NIFTY", Underlying: marketconfig.Instrument{InstrumentID: "NSE:NIFTY50"}},
			{Symbol: "SENSEX", Underlying: marketconfig.Instrument{InstrumentID: "BSE:SENSEX"}},
			{Symbol: "BANKNIFTY", Underlying: marketconfig.Instrument{InstrumentID: "NSE:BANKNIFTY"}},
		},
		ActiveMarkets: []string{"NIFTY", "SENSEX"},
	}
	cfg := resilience.Config{MaxStalenessMS: 5000, Instruments: []resilience.InstrumentMapping{
		{InstrumentID: "NSE:NIFTY50", DhanProviderKey: "IDX_I|13|INDEX", Recoverable: true},
	}}
	policy, recoverable, keys, err := resilienceAuthorityPlan(market, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(policy) != 2 || len(keys) != 1 || len(policy["NSE:NIFTY50"]) != 2 || len(policy["BSE:SENSEX"]) != 1 {
		t.Fatalf("incorrect partial standby policy: %+v", policy)
	}
	if policy["NSE:NIFTY50"][1].Provider != dhan.ProviderName || policy["BSE:SENSEX"][0].Provider != upstox.ProviderName ||
		!recoverable["NSE:NIFTY50"] || recoverable["BSE:SENSEX"] {
		t.Fatalf("incorrect authority or recovery declaration: %+v", policy)
	}
}
