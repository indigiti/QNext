package marketcalendar

import (
	"testing"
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
