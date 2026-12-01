package upstox

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// SharedSubscriptionDemand keeps the two strategy owners distinct while
// producing a deterministic subscription union for a single transport.
// It does not alter either owner's strike or expiry selection. The transport
// must serialize reconciliation and reset its applied state on reconnect.
type SharedSubscriptionDemand struct {
	Production map[string]SubscriptionMode
	Research   map[string]SubscriptionMode
}

// ResearchDemand preserves the existing research Full and Greeks tiers.
func ResearchDemand(plan ResearchPlan) map[string]SubscriptionMode {
	demand := make(map[string]SubscriptionMode, len(plan.FullKeys)+len(plan.GreekKeys))
	for _, key := range plan.GreekKeys {
		demand[key] = ModeOptionGreeks
	}
	for _, key := range plan.FullKeys {
		demand[key] = ModeFull
	}
	return demand
}

func subscriptionModeRank(mode SubscriptionMode) int {
	switch mode {
	case ModeLTPC:
		return 1
	case ModeOptionGreeks:
		return 2
	case ModeFull:
		return 3
	case ModeFullD30:
		return 4
	default:
		return 0
	}
}

// Effective returns an independent union. A research release must never
// remove an instrument still demanded by production, and vice versa.
// Full supersedes Greeks for overlapping keys; field parity must be verified
// against the provider before using such a union for production pricing.
func (d SharedSubscriptionDemand) Effective() (map[string]SubscriptionMode, error) {
	result := make(map[string]SubscriptionMode, len(d.Production)+len(d.Research))
	for _, owner := range []map[string]SubscriptionMode{d.Production, d.Research} {
		for key, mode := range owner {
			if strings.TrimSpace(key) == "" || subscriptionModeRank(mode) == 0 {
				return nil, errors.New("invalid shared subscription demand")
			}
			if subscriptionModeRank(mode) > subscriptionModeRank(result[key]) {
				result[key] = mode
			}
		}
	}
	return result, nil
}

var sharedRequestSequence atomic.Uint64

// The provider documents GUID as unique per request, not per connection.
func sharedRequestGUID(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), sharedRequestSequence.Add(1))
}

// Reconcile produces only the wire changes needed to reach the desired
// union. Pass nil applied after a new connection. The caller commits the
// returned effective map only after every request has been sent successfully.
func (d SharedSubscriptionDemand) Reconcile(guid string, applied map[string]SubscriptionMode) ([]SubscriptionRequest, map[string]SubscriptionMode, error) {
	if strings.TrimSpace(guid) == "" {
		return nil, nil, errors.New("shared subscription guid is required")
	}
	effective, err := d.Effective()
	if err != nil {
		return nil, nil, err
	}
	var removed []string
	added := make(map[SubscriptionMode][]string)
	changed := make(map[SubscriptionMode][]string)
	for key := range applied {
		if _, keep := effective[key]; !keep {
			removed = append(removed, key)
		}
	}
	for key, mode := range effective {
		old, exists := applied[key]
		if !exists {
			added[mode] = append(added[mode], key)
		} else if old != mode {
			changed[mode] = append(changed[mode], key)
		}
	}
	var requests []SubscriptionRequest
	if len(removed) > 0 {
		sort.Strings(removed)
		requests = append(requests, SubscriptionRequest{
			GUID: sharedRequestGUID(guid), Method: MethodUnsubscribe,
			Data: SubscriptionData{InstrumentKeys: removed},
		})
	}
	for _, method := range []SubscriptionMethod{MethodChangeMode, MethodSubscribe} {
		groups := added
		if method == MethodChangeMode {
			groups = changed
		}
		for _, mode := range []SubscriptionMode{ModeLTPC, ModeOptionGreeks, ModeFull, ModeFullD30} {
			keys := groups[mode]
			if len(keys) == 0 {
				continue
			}
			sort.Strings(keys)
			requests = append(requests, SubscriptionRequest{
				GUID: sharedRequestGUID(guid), Method: method,
				Data: SubscriptionData{Mode: mode, InstrumentKeys: keys},
			})
		}
	}
	return requests, effective, nil
}

// ProductionDemand exposes a copy of the existing manager's per-key modes,
// without changing its current subscription or reconnect behavior.
func (s *SubscriptionState) ProductionDemand() map[string]SubscriptionMode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make(map[string]SubscriptionMode, len(s.keyMode))
	for key, mode := range s.keyMode {
		result[key] = mode
	}
	return result
}
