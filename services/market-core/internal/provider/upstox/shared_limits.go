package upstox

import "fmt"

// ValidateStandardSharedDemand checks the unique union, not the sum of
// production and research requests. QNeXT's shared mode does not request D30.
func ValidateStandardSharedDemand(demand SharedSubscriptionDemand) error {
	effective, err := demand.Effective()
	if err != nil {
		return err
	}
	counts := make(map[SubscriptionMode]int)
	for _, mode := range effective {
		counts[mode]++
	}
	limits := map[SubscriptionMode]int{
		ModeLTPC: 5000, ModeOptionGreeks: 3000, ModeFull: 2000,
	}
	if len(counts) > 1 {
		limits[ModeLTPC] = 2000
		limits[ModeOptionGreeks] = 2000
		limits[ModeFull] = 1500
	}
	for _, mode := range []SubscriptionMode{ModeLTPC, ModeOptionGreeks, ModeFull, ModeFullD30} {
		if counts[mode] > limits[mode] {
			return fmt.Errorf("shared Upstox %s capacity exceeded: %d > %d", mode, counts[mode], limits[mode])
		}
	}
	return nil
}
