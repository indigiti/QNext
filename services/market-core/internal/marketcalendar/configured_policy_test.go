package marketcalendar

import (
	"testing"
	"time"
)

func TestConfiguredDerivativeRules(t *testing.T) {
	config := PolicyConfig{Version: "test", Rules: []SessionRule{
		{EffectiveFrom: "2026-12-08", DerivativeClose: 50, Source: "test notice"},
		{EffectiveFrom: "2027-01-04", DerivativeClose: 35, Source: "test correction"},
	}}
	if err := ValidatePolicy(config); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		day  string
		want int
		ok   bool
	}{
		{"2026-12-07", 0, false},
		{"2026-12-08", 50, true},
		{"2026-12-31", 50, true},
		{"2027-01-04", 35, true},
	} {
		got, ok := configuredDerivativeClose(&config, tc.day)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("%s: got %d %v", tc.day, got, ok)
		}
	}
}

func TestRejectInvalidSessionPolicy(t *testing.T) {
	for _, rule := range []SessionRule{
		{EffectiveFrom: "2026-12-07", DerivativeClose: 45, Source: "notice"},
		{EffectiveFrom: "2026-12-40", DerivativeClose: 45, Source: "notice"},
		{EffectiveFrom: "2026-12-08", DerivativeClose: 29, Source: "notice"},
		{EffectiveFrom: "2026-12-08", DerivativeClose: 60, Source: "notice"},
		{EffectiveFrom: "2026-12-08", DerivativeClose: 45},
	} {
		if err := ValidatePolicy(PolicyConfig{Version: "test", Rules: []SessionRule{rule}}); err == nil {
			t.Fatalf("accepted invalid rule %+v", rule)
		}
	}
}

func TestFuturePolicyReloadCannotChangeHistoricalRules(t *testing.T) {
	now := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	current := PolicyConfig{Version: "old", Rules: []SessionRule{
		{EffectiveFrom: "2026-12-08", DerivativeClose: 50, Source: "notice 1"},
	}}
	next := PolicyConfig{Version: "new", Rules: append(append([]SessionRule(nil), current.Rules...), SessionRule{
		EffectiveFrom: "2026-12-09", DerivativeClose: 45, Source: "notice 2",
	})}
	if err := ValidatePolicyAppend(&current, next, now); err != nil {
		t.Fatal(err)
	}
	next.Rules[0].DerivativeClose = 51
	if err := ValidatePolicyAppend(&current, next, now); err == nil {
		t.Fatal("reload accepted a historical edit")
	}
	next.Rules[0] = current.Rules[0]
	if err := ValidatePolicyAppend(&current, next, now.AddDate(0, 0, 1)); err == nil {
		t.Fatal("reload accepted a missed effective date")
	}
}

func TestRollbackOnlyFuturePolicySuffix(t *testing.T) {
	now := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	current := PolicyConfig{Version: "old", Rules: []SessionRule{
		{EffectiveFrom: "2026-12-08", DerivativeClose: 50, Source: "active"},
		{EffectiveFrom: "2026-12-09", DerivativeClose: 45, Source: "future"},
	}, CalendarYears: []CalendarYear{{
		CalendarID: "NSE_FO", Year: 2027, Source: "fixture",
		Holidays: []Holiday{{Date: "2027-01-26", Name: "fixture"}},
	}}}
	next := PolicyConfig{Version: "rollback", Rules: current.Rules[:1]}
	if err := ValidatePolicyAppend(&current, next, now); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePolicyAppend(&current, PolicyConfig{Version: "bad"}, now); err == nil {
		t.Fatal("rollback removed an active rule")
	}
	if err := ValidatePolicyAppend(&current, next, now.AddDate(1, 0, 0)); err == nil {
		t.Fatal("rollback removed an already effective entry")
	}
}
