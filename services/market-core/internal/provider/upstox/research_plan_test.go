package upstox

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestBuildResearchPlanTiersCurrentAndNextExpiry(t *testing.T) {
	contracts := makeResearchContracts("NSE_INDEX|Nifty 50", []string{"2026-10-01", "2026-10-08"}, 24000, 50, 25)
	plan, err := BuildResearchPlan(
		contracts,
		"NSE_INDEX|Nifty 50",
		24012,
		time.Date(2026, 9, 27, 6, 0, 0, 0, time.UTC),
		20,
		5,
	)
	if err != nil {
		t.Fatal(err)
	}
	if plan.ATM != 24000 || plan.CurrentExpiry != "2026-10-01" || plan.NextExpiry != "2026-10-08" {
		t.Fatalf("unexpected plan identity: %+v", plan)
	}
	if len(plan.FullKeys) != 22 {
		t.Fatalf("full tier = %d, want 22", len(plan.FullKeys))
	}
	if len(plan.GreekKeys) != 142 {
		t.Fatalf("greek tier = %d, want 142", len(plan.GreekKeys))
	}
	if len(plan.Contracts) != 164 {
		t.Fatalf("selected contracts = %d, want 164", len(plan.Contracts))
	}
}

func TestBuildResearchPlanRequiresTwoExpiries(t *testing.T) {
	contracts := makeResearchContracts("NSE_INDEX|Nifty 50", []string{"2026-10-01"}, 24000, 50, 25)
	_, err := BuildResearchPlan(
		contracts,
		"NSE_INDEX|Nifty 50",
		24000,
		time.Date(2026, 9, 27, 6, 0, 0, 0, time.UTC),
		20,
		5,
	)
	if err == nil {
		t.Fatal("expected two-expiry validation error")
	}
}

func makeResearchContracts(underlying string, expiries []string, atm, interval float64, wings int) []OptionContract {
	var contracts []OptionContract
	for _, expiry := range expiries {
		for offset := -wings; offset <= wings; offset++ {
			strike := atm + float64(offset)*interval
			for _, side := range []string{"CE", "PE"} {
				key := fmt.Sprintf("NSE_FO|%s|%.0f|%s", expiry, strike, side)
				contracts = append(contracts, OptionContract{
					Name:             "NIFTY",
					Expiry:           expiry,
					InstrumentKey:    key,
					TradingSymbol:    key,
					InstrumentType:   side,
					UnderlyingKey:    underlying,
					UnderlyingSymbol: "NIFTY",
					StrikePrice:      strike,
				})
			}
		}
	}
	return contracts
}

func TestResearchPlanPromotesNextIndexExpiryAtCutoff(t *testing.T) {
	const underlying = "NSE_INDEX|Nifty 50"
	expiries := []string{"2026-12-17", "2026-12-24", "2026-12-31"}
	contracts := makeResearchContracts(underlying, expiries, 24000, 50, 2)
	cutoff := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	before, err := BuildResearchPlan(contracts, underlying, 24000, cutoff.Add(-time.Millisecond), 2, 1)
	if err != nil || before.CurrentExpiry != expiries[0] || before.NextExpiry != expiries[1] {
		t.Fatalf("pre-cutoff plan: %+v %v", before, err)
	}
	after, err := BuildResearchPlan(contracts, underlying, 24000, cutoff, 2, 1)
	if err != nil || after.CurrentExpiry != expiries[1] || after.NextExpiry != expiries[2] || after.ATM != before.ATM {
		t.Fatalf("expiry rollover at unchanged ATM: %+v %v", after, err)
	}
	for _, key := range after.FullKeys {
		if after.Contracts[key].Expiry != expiries[1] {
			t.Fatal("full subscription tier retained an expired contract")
		}
	}
	for _, contract := range after.Contracts {
		if contract.Expiry == expiries[0] {
			t.Fatal("expired contract retained in research demand")
		}
	}
	if ResearchExpiryUnavailable("NSE_EQ|fixture", expiries[0], cutoff) {
		t.Fatal("index-only expiry cutoff applied to stock options")
	}
	// No silent downgrade to a one-expiry plan when the replacement
	// chain is incomplete.
	if _, err := BuildResearchPlan(makeResearchContracts(underlying, expiries[:2], 24000, 50, 2), underlying, 24000, cutoff, 2, 1); err == nil {
		t.Fatal("incomplete replacement expiry chain accepted")
	}
}

func TestResearchATMCompletePairAndTieParity(t *testing.T) {
	const expiry = "2026-12-24"
	const underlying = "NSE_INDEX|Nifty 50"
	contracts := makeResearchContracts(underlying, []string{expiry}, 24000, 50, 2)
	contracts = append(contracts, OptionContract{Expiry: expiry, StrikePrice: 24025, InstrumentType: "CE"})
	for _, spot := range []float64{23900, 23925, 24025, 24150} {
		plan, err := BuildCurrentExpiryResearchPlan(contracts, underlying, spot, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), 2, 1)
		atm, ok := ResearchATM(contracts, expiry, spot)
		if err != nil || !ok || atm != plan.ATM {
			t.Fatalf("ATM parity at %v: %v vs %v (%v)", spot, atm, plan.ATM, err)
		}
	}
	for _, spot := range []float64{math.NaN(), math.Inf(1), 0} {
		if _, ok := ResearchATM(contracts, expiry, spot); ok {
			t.Fatal("invalid spot accepted")
		}
	}
}
