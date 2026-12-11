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

func TestSharedCapacityAdmissionUsesUnionAndLocalBudget(t *testing.T) {
	demand := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{"a": ModeLTPC, "b": ModeFull},
		Research:   map[string]SubscriptionMode{"b": ModeFull, "c": ModeOptionGreeks},
	}
	if err := ValidateSharedCapacity(PoolPolicy{MaxConnections: 1, KeysPerConnection: 3}, demand); err != nil {
		t.Fatal("overlapping keys should count once:", err)
	}
	if err := ValidateSharedCapacity(PoolPolicy{MaxConnections: 1, KeysPerConnection: 2}, demand); err == nil {
		t.Fatal("single socket local limit ignored")
	}
	if err := ValidateSharedCapacity(PoolPolicy{MaxConnections: 2, KeysPerConnection: 2}, demand); err != nil {
		t.Fatal("valid two socket plan rejected:", err)
	}
	if err := ValidateSharedCapacity(PoolPolicy{MaxConnections: 3, KeysPerConnection: 2}, demand); err == nil {
		t.Fatal("unentitled socket budget accepted")
	}
	if len(demand.Production) != 2 || len(demand.Research) != 2 {
		t.Fatal("admission mutated owner demand")
	}
}
