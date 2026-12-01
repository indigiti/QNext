package main

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
)

// A one-connection budget deliberately retains the existing fast path.
func upstoxPoolPolicy() (upstox.PoolPolicy, bool, error) {
	connections, err := strconv.Atoi(env("QNEXT_UPSTOX_POOL_MAX_CONNECTIONS", "1"))
	if err != nil {
		return upstox.PoolPolicy{}, false, errors.New("invalid Upstox pool connection budget")
	}
	keys, err := strconv.Atoi(env("QNEXT_UPSTOX_POOL_KEYS_PER_CONNECTION", "1000"))
	if err != nil {
		return upstox.PoolPolicy{}, false, errors.New("invalid Upstox pool local capacity")
	}
	plus := env("QNEXT_UPSTOX_POOL_PLUS", "0")
	if plus != "0" && plus != "1" {
		return upstox.PoolPolicy{}, false, errors.New("invalid Upstox Plus pool entitlement setting")
	}
	policy := upstox.PoolPolicy{Plus: plus == "1", MaxConnections: connections, KeysPerConnection: keys}
	if _, err := upstox.PlanSharedPool(policy, upstox.SharedSubscriptionDemand{}, nil); err != nil {
		return policy, false, err
	}
	if connections > 1 && strings.TrimSpace(os.Getenv("QNEXT_SHARED_UPSTOX")) != "1" {
		return policy, false, errors.New("Upstox pooling requires shared transport ownership")
	}
	return policy, connections > 1, nil
}
