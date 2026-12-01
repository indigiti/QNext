package upstox

import (
	"fmt"
	"sort"
)

// PoolPolicy is an explicit per-user capacity policy. KeysPerConnection is
// a local operational ceiling, not additional entitlement from Upstox.
// The caller must account for connections used outside this process.
type PoolPolicy struct {
	Plus              bool
	MaxConnections    int
	KeysPerConnection int
}

// PoolPlan assigns each instrument to exactly one stable, zero-based socket
// slot. Empty slots are omitted. It describes desired state, not live sockets.
type PoolPlan map[string]int

// PlanSharedPool validates the complete user-level demand before assigning
// socket slots. Existing assignments are retained where possible so a basket
// rotation does not unnecessarily move an unchanged instrument.
// Neither the supplied demand nor the previous plan is modified.
func PlanSharedPool(policy PoolPolicy, demand SharedSubscriptionDemand, previous PoolPlan) (PoolPlan, error) {
	maxConnections := 2
	if policy.Plus {
		maxConnections = 5
	}
	if policy.MaxConnections < 1 || policy.MaxConnections > maxConnections {
		return nil, fmt.Errorf("invalid Upstox connection budget: %d", policy.MaxConnections)
	}
	if policy.KeysPerConnection < 1 || policy.KeysPerConnection > 5000 {
		return nil, fmt.Errorf("invalid Upstox local socket capacity: %d", policy.KeysPerConnection)
	}
	effective, err := demand.Effective()
	if err != nil {
		return nil, err
	}
	counts := make(map[SubscriptionMode]int)
	keys := make([]string, 0, len(effective))
	for key, mode := range effective {
		counts[mode]++
		keys = append(keys, key)
	}
	if err := validatePoolCounts(policy, counts); err != nil {
		return nil, err
	}
	if len(effective) > policy.MaxConnections*policy.KeysPerConnection {
		return nil, fmt.Errorf("Upstox local pool capacity exceeded")
	}
	sort.Strings(keys)
	plan := make(PoolPlan, len(keys))
	load := make([]int, policy.MaxConnections)
	for _, key := range keys {
		slot, exists := previous[key]
		if exists && slot >= 0 && slot < len(load) && load[slot] < policy.KeysPerConnection {
			plan[key] = slot
			load[slot]++
		}
	}
	for _, key := range keys {
		if _, exists := plan[key]; exists {
			continue
		}
		for slot := range load {
			if load[slot] < policy.KeysPerConnection {
				plan[key] = slot
				load[slot]++
				break
			}
		}
	}
	return plan, nil
}

// Validate both the accepted plan and the conservative in-flight mode union.
func validatePoolCounts(policy PoolPolicy, counts map[SubscriptionMode]int) error {
	limits := map[SubscriptionMode]int{
		ModeLTPC: 5000, ModeOptionGreeks: 3000, ModeFull: 2000, ModeFullD30: 0,
	}
	if policy.Plus {
		// Retain the conservative D30 ceiling even in mixed mode.
		limits[ModeFullD30] = 50
	}
	if len(counts) > 1 {
		limits[ModeLTPC] = 2000
		limits[ModeOptionGreeks] = 2000
		limits[ModeFull] = 1500
	}
	for _, mode := range []SubscriptionMode{ModeLTPC, ModeOptionGreeks, ModeFull, ModeFullD30} {
		if counts[mode] > limits[mode] {
			return fmt.Errorf("Upstox user demand for %s exceeds capacity (%d > %d)", mode, counts[mode], limits[mode])
		}
	}
	return nil
}
