package upstox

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
	return validatePoolCounts(PoolPolicy{}, counts)
}
