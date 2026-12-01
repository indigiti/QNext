package upstox

import (
	"fmt"
	"reflect"
	"testing"
)

func TestPlanSharedPoolStableUnion(t *testing.T) {
	policy := PoolPolicy{MaxConnections: 2, KeysPerConnection: 2}
	demand := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{"a": ModeLTPC, "b": ModeFull},
		Research:   map[string]SubscriptionMode{"b": ModeFull, "c": ModeOptionGreeks},
	}
	first, err := PlanSharedPool(policy, demand, nil)
	if err != nil || !reflect.DeepEqual(first, PoolPlan{"a": 0, "b": 0, "c": 1}) {
		t.Fatalf("unexpected initial plan: %v, %v", first, err)
	}
	delete(demand.Production, "a")
	demand.Research["d"] = ModeFull
	next, err := PlanSharedPool(policy, demand, first)
	if err != nil || !reflect.DeepEqual(next, PoolPlan{"b": 0, "c": 1, "d": 0}) {
		t.Fatalf("unexpected rotation: %v, %v", next, err)
	}
	delete(demand.Research, "b")
	delete(demand.Research, "c")
	next, err = PlanSharedPool(policy, demand, next)
	if err != nil || !reflect.DeepEqual(next, PoolPlan{"b": 0, "d": 0}) {
		t.Fatalf("unexpected owner release: %v, %v", next, err)
	}
	if !reflect.DeepEqual(first, PoolPlan{"a": 0, "b": 0, "c": 1}) {
		t.Fatal("previous plan was mutated")
	}
}

func TestPlanSharedPoolSingleByPolicy(t *testing.T) {
	demand := SharedSubscriptionDemand{Production: map[string]SubscriptionMode{"a": ModeLTPC, "b": ModeLTPC}}
	plan, err := PlanSharedPool(PoolPolicy{MaxConnections: 1, KeysPerConnection: 2}, demand, nil)
	if err != nil || !reflect.DeepEqual(plan, PoolPlan{"a": 0, "b": 0}) {
		t.Fatalf("unexpected single plan: %v, %v", plan, err)
	}
	demand.Production["c"] = ModeLTPC
	if plan, err := PlanSharedPool(PoolPolicy{MaxConnections: 1, KeysPerConnection: 2}, demand, nil); err == nil || plan != nil {
		t.Fatalf("expected atomic capacity refusal: %v, %v", plan, err)
	}
}

func TestPlanSharedPoolProviderLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy PoolPolicy
		mode   SubscriptionMode
		count  int
		mixed  bool
		fail   bool
	}{
		{"standard connection ceiling", PoolPolicy{MaxConnections: 3, KeysPerConnection: 5000}, ModeLTPC, 1, false, true},
		{"plus connection ceiling", PoolPolicy{Plus: true, MaxConnections: 6, KeysPerConnection: 5000}, ModeLTPC, 1, false, true},
		{"pure full boundary", PoolPolicy{MaxConnections: 2, KeysPerConnection: 1000}, ModeFull, 2000, false, false},
		{"mixed full overflow", PoolPolicy{MaxConnections: 2, KeysPerConnection: 1000}, ModeFull, 1501, true, true},
		{"mixed full boundary", PoolPolicy{MaxConnections: 2, KeysPerConnection: 1000}, ModeFull, 1500, true, false},
		{"user wide LTPC overflow", PoolPolicy{MaxConnections: 2, KeysPerConnection: 5000}, ModeLTPC, 5001, false, true},
		{"standard D30 unavailable", PoolPolicy{MaxConnections: 1, KeysPerConnection: 100}, ModeFullD30, 1, false, true},
		{"plus D30 boundary", PoolPolicy{Plus: true, MaxConnections: 5, KeysPerConnection: 100}, ModeFullD30, 50, false, false},
		{"plus D30 conservative overflow", PoolPolicy{Plus: true, MaxConnections: 5, KeysPerConnection: 100}, ModeFullD30, 51, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			demand := SharedSubscriptionDemand{Production: make(map[string]SubscriptionMode)}
			for i := 0; i < tc.count; i++ {
				demand.Production[fmt.Sprintf("key-%d", i)] = tc.mode
			}
			if tc.mixed {
				demand.Production["mixed"] = ModeLTPC
			}
			plan, err := PlanSharedPool(tc.policy, demand, nil)
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected result: %v", err)
			}
			if tc.fail && plan != nil {
				t.Fatal("partial plan returned")
			}
			if !tc.fail && len(plan) != len(demand.Production) {
				t.Fatal("missing keys")
			}
		})
	}
}
