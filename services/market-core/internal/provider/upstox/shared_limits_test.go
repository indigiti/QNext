package upstox

import (
	"fmt"
	"testing"
)

func TestValidateStandardSharedDemandDeduplicatesAndEnforcesMixedLimits(t *testing.T) {
	d := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{"spot": ModeLTPC},
		Research:   make(map[string]SubscriptionMode),
	}
	for i := 0; i < 1500; i++ {
		d.Research[fmt.Sprintf("option-%d", i)] = ModeFull
	}
	d.Production["option-0"] = ModeFull
	if err := ValidateStandardSharedDemand(d); err != nil {
		t.Fatal(err)
	}
	d.Research["overflow"] = ModeFull
	if err := ValidateStandardSharedDemand(d); err == nil {
		t.Fatal("mixed-mode overflow accepted")
	}
}

func TestSharedSubscriptionRequestGUIDsAreUnique(t *testing.T) {
	d := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{"spot": ModeLTPC},
		Research:   map[string]SubscriptionMode{"option": ModeFull},
	}
	seen := make(map[string]bool)
	for i := 0; i < 2; i++ {
		requests, _, err := d.Reconcile("fixture", nil)
		if err != nil || len(requests) != 2 {
			t.Fatalf("unexpected requests: %v %v", requests, err)
		}
		for _, request := range requests {
			if seen[request.GUID] {
				t.Fatal("duplicate provider request GUID")
			}
			seen[request.GUID] = true
		}
	}
}
