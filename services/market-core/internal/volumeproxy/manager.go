package volumeproxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

const ProxyProvider = "upstox-futures-proxy"

var indiaLocation = time.FixedZone("IST", 5*60*60+30*60)

type Market struct {
	Symbol             string
	Exchange           string
	CalendarID         string
	TargetInstrumentID string
}

type Subscriber interface {
	Subscribe(context.Context, []string) error
	Unsubscribe(context.Context, []string) error
}

// FullModeRepairer only reasserts existing futures subscriptions. Unlike
// Subscribe, this must never add new provider keys or increase feed demand.
type FullModeRepairer interface {
	ReassertFull(context.Context, []string) error
}

// FullModeRenewer is used only after an ordinary change_mode repair fails
// to revive a truly silent active futures feed. The implementation must
// preserve desired subscriptions and reject keys that are no longer enabled.
type FullModeRenewer interface {
	RenewFull(context.Context, []string) error
}

const (
	silentFuturesAfter  = 2 * time.Minute
	silentVolumeAfter   = 5 * time.Minute
	proxyRepairCooldown = 5 * time.Minute
	proxyRenewCooldown  = 15 * time.Minute
	maxRenewPerSession  = 2
	maxUnderlyingAge    = 45 * time.Second
)

type Manager struct {
	mu sync.Mutex

	Source      upstox.FutureContractSource
	AccessToken string
	Registry    *symbol.Registry
	Subscriber  Subscriber
	Markets     []Market
	// AutoRenew is explicitly opted in on staging. Routine soft reassertion
	// remains active regardless of this stronger unsubscribe/subscribe gate.
	AutoRenew bool

	byInstrument      map[string]binding
	targets           map[string]*targetState
	providerKeys      map[string]bool
	lastRefreshDay    string
	lastRefreshFailed bool
}

type binding struct {
	targetID    string
	providerKey string
	expiry      string
}

type liquidity struct {
	seen             bool
	cumulativeVolume float64
	openInterest     float64
}

type targetState struct {
	currentID string
	nextID    string
	activeID  string
	current   liquidity
	next      liquidity
	session   string

	firstUnderlyingAt  time.Time
	lastUnderlyingAt   time.Time
	lastActiveFeedAt   time.Time
	lastVolumeAt       time.Time
	lastRepairAt       time.Time
	lastRepairFailed   bool
	repairAttempts     uint64
	silentReassertions uint64
	lastRenewAt        time.Time
	renewAttempts      uint64
	lastRecoveryAction string
}

func (s *targetState) preserveLiveDuringRefresh(live *targetState) {
	if live == nil {
		return
	}
	// Futures discovery and provider subscription calls run without the manager
	// lock. A tick may update the live state during that work. Never commit the
	// earlier snapshot over those newer observations.
	if s.currentID == live.currentID && s.nextID == live.nextID {
		*s = *live
		return
	}
	// A genuine contract change must not inherit the old contract's volume
	// or feed health, but matching contracts keep the newest liquidity state.
	if s.currentID == live.currentID {
		s.current = live.current
	}
	if s.nextID == live.nextID {
		s.next = live.next
	}
	if live.lastUnderlyingAt.After(s.lastUnderlyingAt) {
		s.firstUnderlyingAt = live.firstUnderlyingAt
		s.lastUnderlyingAt = live.lastUnderlyingAt
	}
	if live.activeID == s.currentID || live.activeID == s.nextID {
		s.activeID = live.activeID
		s.session = live.session
		s.lastActiveFeedAt = live.lastActiveFeedAt
		s.lastVolumeAt = live.lastVolumeAt
		s.lastRepairAt = live.lastRepairAt
		s.lastRepairFailed = live.lastRepairFailed
		s.repairAttempts = live.repairAttempts
		s.silentReassertions = live.silentReassertions
		s.lastRenewAt = live.lastRenewAt
		s.renewAttempts = live.renewAttempts
		s.lastRecoveryAction = live.lastRecoveryAction
	}
}

func New(
	source upstox.FutureContractSource,
	accessToken string,
	registry *symbol.Registry,
	subscriber Subscriber,
	markets []Market,
) (*Manager, error) {
	if source == nil || registry == nil || subscriber == nil {
		return nil, errors.New("volume proxy requires source, registry, and subscriber")
	}
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("volume proxy requires Upstox access token")
	}
	return &Manager{
		Source:       source,
		AccessToken:  accessToken,
		Registry:     registry,
		Subscriber:   subscriber,
		Markets:      append([]Market(nil), markets...),
		byInstrument: make(map[string]binding),
		targets:      make(map[string]*targetState),
		providerKeys: make(map[string]bool),
	}, nil
}

func (m *Manager) Refresh(ctx context.Context, at time.Time) error {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	today := at.In(indiaLocation).Format("2006-01-02")

	// Snapshot healthy routes before discovery. A temporary Upstox instrument
	// search failure must not evict a still-valid futures-volume subscription.
	m.mu.Lock()
	previousBindings := make(map[string]binding, len(m.byInstrument))
	for id, route := range m.byInstrument {
		previousBindings[id] = route
	}
	previousTargets := make(map[string]targetState, len(m.targets))
	for id, state := range m.targets {
		previousTargets[id] = *state
	}
	oldProviderKeys := make(map[string]bool, len(m.providerKeys))
	for key := range m.providerKeys {
		oldProviderKeys[key] = true
	}
	m.mu.Unlock()

	nextBindings := make(map[string]binding)
	nextTargets := make(map[string]*targetState)
	nextProviderKeys := make(map[string]bool)
	var refreshErr error

	// Keep only unexpired contracts if discovery is temporarily unavailable.
	// A previously active expired contract is never used to create volume.
	retainPrevious := func(targetID string) {
		previous, exists := previousTargets[targetID]
		if !exists {
			return
		}
		for _, id := range []string{previous.currentID, previous.nextID} {
			route, found := previousBindings[id]
			if id != "" && found && route.expiry >= today {
				nextBindings[id] = route
				nextProviderKeys[route.providerKey] = true
			}
		}
		retained := previous
		_, currentValid := nextBindings[retained.currentID]
		_, nextValid := nextBindings[retained.nextID]
		if !currentValid {
			if !nextValid {
				return
			}
			retained.currentID = retained.nextID
			retained.current = retained.next
			retained.nextID = ""
			retained.next = liquidity{}
		} else if !nextValid {
			retained.nextID = ""
			retained.next = liquidity{}
		}
		if retained.activeID != retained.currentID && retained.activeID != retained.nextID {
			retained.activeID = retained.currentID
		}
		nextTargets[targetID] = &retained
	}

	for _, market := range m.Markets {
		contracts, err := m.Source.Futures(
			ctx,
			m.AccessToken,
			market.Symbol,
			market.Exchange,
		)
		if err != nil {
			refreshErr = errors.Join(refreshErr, fmt.Errorf("%s futures: %w", market.Symbol, err))
			retainPrevious(market.TargetInstrumentID)
			continue
		}
		selected := selectLiveFutures(contracts, market.Symbol, today)
		if len(selected) == 0 {
			refreshErr = errors.Join(refreshErr, fmt.Errorf("%s futures: no live contracts", market.Symbol))
			retainPrevious(market.TargetInstrumentID)
			continue
		}

		ids := make([]string, 0, len(selected))
		for _, contract := range selected {
			instrumentID := canonicalFutureID(contract, market.Symbol)
			exchange := strings.ToUpper(strings.TrimSpace(contract.Exchange))
			if exchange == "" {
				exchange = strings.ToUpper(strings.TrimSpace(market.Exchange))
			}
			if err := m.Registry.Ensure(symbol.Instrument{
				ID:         instrumentID,
				Symbol:     contract.TradingSymbol,
				Name:       contract.TradingSymbol,
				AssetClass: "FUTURE",
				Exchange:   exchange,
				Currency:   "INR",
				Timezone:   "Asia/Kolkata",
				CalendarID: futuresCalendarID(market.Exchange, market.CalendarID),
				Visible:    false,
			}); err != nil {
				refreshErr = errors.Join(refreshErr, fmt.Errorf("%s future registry: %w", market.Symbol, err))
				continue
			}
			if err := m.Registry.EnsureProvider(symbol.ProviderInstrument{
				Provider:     upstox.ProviderName,
				InstrumentID: instrumentID,
				ProviderKey:  contract.InstrumentKey,
			}); err != nil {
				refreshErr = errors.Join(refreshErr, fmt.Errorf("%s future mapping: %w", market.Symbol, err))
				continue
			}

			ids = append(ids, instrumentID)
			nextBindings[instrumentID] = binding{
				targetID:    market.TargetInstrumentID,
				providerKey: contract.InstrumentKey,
				expiry:      contract.Expiry,
			}
			nextProviderKeys[contract.InstrumentKey] = true
		}
		if len(ids) == 0 {
			retainPrevious(market.TargetInstrumentID)
			continue
		}

		state := &targetState{currentID: ids[0], activeID: ids[0]}
		if len(ids) > 1 {
			state.nextID = ids[1]
		}

		if previous, ok := previousTargets[market.TargetInstrumentID]; ok {
			// A retry for another market must not reset this market's liquidity
			// or undo a futures roll that has already occurred today.
			state.session = previous.session
			if previous.currentID == state.currentID {
				state.current = previous.current
			}
			if previous.nextID == state.nextID {
				state.next = previous.next
			}
			if previous.activeID == state.currentID || previous.activeID == state.nextID {
				state.activeID = previous.activeID
			}
			// Keep source health and repair cooldown on same-day rediscovery.
			// Clear the old futures health when the selected contract changes.
			state.firstUnderlyingAt = previous.firstUnderlyingAt
			state.lastUnderlyingAt = previous.lastUnderlyingAt
			state.lastRepairAt = previous.lastRepairAt
			state.lastRepairFailed = previous.lastRepairFailed
			state.repairAttempts = previous.repairAttempts
			state.lastRenewAt = previous.lastRenewAt
			state.renewAttempts = previous.renewAttempts
			if state.activeID == previous.activeID {
				state.lastActiveFeedAt = previous.lastActiveFeedAt
				state.lastVolumeAt = previous.lastVolumeAt
				state.silentReassertions = previous.silentReassertions
				state.lastRecoveryAction = previous.lastRecoveryAction
			}
		}
		nextTargets[market.TargetInstrumentID] = state
	}

	var added []string
	for key := range nextProviderKeys {
		if !oldProviderKeys[key] {
			added = append(added, key)
		}
	}
	var removed []string
	for key := range oldProviderKeys {
		if !nextProviderKeys[key] {
			removed = append(removed, key)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)

	if len(added) > 0 {
		if err := m.Subscriber.Subscribe(ctx, added); err != nil {
			m.markRefreshFailed()
			return errors.Join(refreshErr, err)
		}
	}
	if len(removed) > 0 {
		if err := m.Subscriber.Unsubscribe(ctx, removed); err != nil {
			m.markRefreshFailed()
			return errors.Join(refreshErr, err)
		}
	}

	m.mu.Lock()
	for targetID, proposed := range nextTargets {
		proposed.preserveLiveDuringRefresh(m.targets[targetID])
	}
	m.byInstrument = nextBindings
	m.targets = nextTargets
	m.providerKeys = nextProviderKeys
	m.lastRefreshDay = today
	m.lastRefreshFailed = refreshErr != nil
	m.mu.Unlock()
	return refreshErr
}

func (m *Manager) markRefreshFailed() {
	m.mu.Lock()
	m.lastRefreshFailed = true
	m.mu.Unlock()
}

func (m *Manager) refreshDue(at time.Time) bool {
	day := at.In(indiaLocation).Format("2006-01-02")
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastRefreshDay != day || m.lastRefreshFailed
}

// RepairSilent reasserts Full mode only when index prices remain fresh but the
// already-subscribed futures data or its traded quantity is missing. Regular
// no-trade/zero-volume ticks are not converted into fabricated activity.
func (m *Manager) RepairSilent(ctx context.Context, at time.Time) error {
	if !inRegularSession(at) {
		return nil
	}
	repairer, ok := m.Subscriber.(FullModeRepairer)
	if !ok {
		return errors.New("futures subscription does not support full-mode recovery")
	}
	type repair struct {
		symbol       string
		targetID     string
		keys         []string
		renew        bool
		sourceSilent bool
	}
	var repairs []repair
	m.mu.Lock()
	for _, market := range m.Markets {
		state := m.targets[market.TargetInstrumentID]
		if state == nil || state.firstUnderlyingAt.IsZero() ||
			!underlyingWasUsable(state.lastUnderlyingAt, at) {
			continue
		}
		sourceSince := state.firstUnderlyingAt
		if !state.lastActiveFeedAt.IsZero() {
			sourceSince = state.lastActiveFeedAt
		}
		volumeSince := state.firstUnderlyingAt
		if !state.lastVolumeAt.IsZero() {
			volumeSince = state.lastVolumeAt
		}
		if at.Sub(sourceSince) < silentFuturesAfter &&
			at.Sub(volumeSince) < silentVolumeAfter {
			continue
		}
		cooldown := proxyRepairCooldown
		if state.lastRepairFailed {
			// Failed sends (e.g. a full/disconnected update queue) must not
			// leave live volume missing for another five minutes.
			cooldown = time.Minute
		}
		if !state.lastRepairAt.IsZero() && at.Sub(state.lastRepairAt) < cooldown {
			continue
		}
		// Only escalate when the active futures feed itself is silent,
		// not when a live but quiet feed reports no traded quantity.
		// Never cycle keys outside the configured enabled market set.
		sourceSilent := at.Sub(sourceSince) >= silentFuturesAfter
		_, canRenew := m.Subscriber.(FullModeRenewer)
		renew := m.AutoRenew && canRenew && sourceSilent &&
			state.silentReassertions > 0 && state.renewAttempts < maxRenewPerSession &&
			(state.lastRenewAt.IsZero() || at.Sub(state.lastRenewAt) >= proxyRenewCooldown)
		var keys []string
		for _, id := range []string{state.currentID, state.nextID} {
			// Soft mode reassertion covers the current/next futures pair.
			// Hard renewal touches *only the silent active contract* and
			// leaves the healthy next contract's live subscription intact.
			if renew && id != state.activeID {
				continue
			}
			if route, ok := m.byInstrument[id]; ok && route.expiry >= at.In(indiaLocation).Format("2006-01-02") &&
				!marketcalendar.IndexExpiryClosed(at, route.expiry) {
				keys = append(keys, route.providerKey)
			}
		}
		if len(keys) == 0 {
			continue
		}
		state.lastRepairAt = at
		state.repairAttempts++
		if renew {
			state.lastRenewAt = at
			state.renewAttempts++
		}
		repairs = append(repairs, repair{symbol: market.Symbol, targetID: market.TargetInstrumentID,
			keys: keys, renew: renew, sourceSilent: sourceSilent})
	}
	m.mu.Unlock()

	if len(repairs) == 0 {
		return nil
	}
	var result error
	for _, repair := range repairs {
		// Do not block the watchdog indefinitely when the Upstox writer is
		// disconnected and its bounded update queue is full.
		repairCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		action := "change_mode"
		if repair.renew {
			action = "renew_subscription"
			err = m.Subscriber.(FullModeRenewer).RenewFull(repairCtx, repair.keys)
		} else {
			err = repairer.ReassertFull(repairCtx, repair.keys)
		}
		cancel()
		m.mu.Lock()
		if state := m.targets[repair.targetID]; state != nil && state.lastRepairAt.Equal(at) {
			state.lastRepairFailed = err != nil
			state.lastRecoveryAction = action
			if err == nil && repair.renew {
				state.silentReassertions = 0
			} else if err == nil && repair.sourceSilent {
				state.silentReassertions++
			}
		}
		m.mu.Unlock()
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s futures %s recovery: %w", repair.symbol, action, err))
			continue
		}
		log.Printf("index futures volume watchdog: %s for %s (enabled subscription only)", action, repair.symbol)
	}
	return result
}

func inRegularSession(at time.Time) bool {
	local := at.In(indiaLocation)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false
	}
	minute := local.Hour()*60 + local.Minute()
	return minute >= 9*60+15 && minute < 15*60+marketcalendar.EquityDerivativeCloseMinute(at)
}

// Cash-index price stops updating at 15:30. During the post-cash portion
// of F&O trading, a recent final spot observation is sufficient to continue
// checking the *independent* futures feed. Do not weaken stale-price checks
// earlier in the cash session or accept yesterday's spot state.
func underlyingWasUsable(last, now time.Time) bool {
	if last.IsZero() || now.Before(last) {
		return false
	}
	if now.Sub(last) <= maxUnderlyingAge {
		return true
	}
	local := now.In(indiaLocation)
	closeAt := time.Date(local.Year(), local.Month(), local.Day(), 15, 30, 0, 0, indiaLocation)
	derivativeClose := closeAt.Add(time.Duration(marketcalendar.EquityDerivativeCloseMinute(now)-30) * time.Minute)
	lastLocal := last.In(indiaLocation)
	return !local.Before(closeAt) && local.Before(derivativeClose) &&
		!lastLocal.Before(closeAt.Add(-2*time.Minute)) &&
		lastLocal.Before(closeAt) &&
		lastLocal.Format("2006-01-02") == local.Format("2006-01-02")
}

// Status reports the health of the *separate* futures-volume stream, not just
// the index price stream, so operators can distinguish source failure from an
// empty volume histogram without inspecting secrets or broker credentials.
func (m *Manager) Status() any {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make(map[string]any, len(m.Markets))
	now := time.Now().UTC()
	for _, market := range m.Markets {
		state := m.targets[market.TargetInstrumentID]
		if state == nil {
			result[market.Symbol] = map[string]any{"status": "NO_FUTURES_CONTRACT"}
			continue
		}
		status := "WAITING_FOR_PRICE"
		if !inRegularSession(now) {
			status = "OUTSIDE_SESSION"
		} else if underlyingWasUsable(state.lastUnderlyingAt, now) {
			status = "HEALTHY"
			if state.lastActiveFeedAt.IsZero() || now.Sub(state.lastActiveFeedAt) >= silentFuturesAfter {
				status = "FUTURES_FEED_SILENT"
			} else if state.lastVolumeAt.IsZero() || now.Sub(state.lastVolumeAt) >= silentVolumeAfter {
				status = "VOLUME_MISSING"
			}
		}
		result[market.Symbol] = map[string]any{
			"status":               status,
			"active_future":        state.activeID,
			"last_index_at_ms":     timeMillis(state.lastUnderlyingAt),
			"last_future_at_ms":    timeMillis(state.lastActiveFeedAt),
			"last_volume_at_ms":    timeMillis(state.lastVolumeAt),
			"last_repair_at_ms":    timeMillis(state.lastRepairAt),
			"repair_attempts":      state.repairAttempts,
			"last_repair_failed":   state.lastRepairFailed,
			"auto_renew_enabled":   m.AutoRenew,
			"last_renew_at_ms":     timeMillis(state.lastRenewAt),
			"renew_attempts":       state.renewAttempts,
			"silent_reassertions":  state.silentReassertions,
			"last_recovery_action": state.lastRecoveryAction,
		}
	}
	return result
}

func timeMillis(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UnixMilli()
}

func (m *Manager) Run(ctx context.Context) {
	// Retry incomplete startup/daily discovery while preserving successful
	// market subscriptions. The prior 15m loop waited until the next day.
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if m.refreshDue(now) {
				if err := m.Refresh(ctx, now.UTC()); err != nil && ctx.Err() == nil {
					log.Printf("index futures volume proxy refresh retry: %v", err)
				}
			}
			if err := m.RepairSilent(ctx, now.UTC()); err != nil && ctx.Err() == nil {
				log.Printf("index futures volume watchdog: %v", err)
			}
		}
	}
}

func (m *Manager) Route(tick domain.Tick) (domain.Tick, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if state := m.targets[tick.InstrumentID]; state != nil && tick.Price > 0 && !tick.EventTime.IsZero() {
		session := tick.EventTime.In(indiaLocation).Format("2006-01-02")
		if state.lastUnderlyingAt.IsZero() ||
			state.lastUnderlyingAt.In(indiaLocation).Format("2006-01-02") != session {
			state.firstUnderlyingAt = tick.EventTime
			state.lastActiveFeedAt = time.Time{}
			state.lastVolumeAt = time.Time{}
			state.lastRepairAt = time.Time{}
			state.lastRepairFailed = false
			state.silentReassertions = 0
			state.lastRenewAt = time.Time{}
			state.renewAttempts = 0
			state.lastRecoveryAction = ""
		}
		if tick.EventTime.After(state.lastUnderlyingAt) {
			state.lastUnderlyingAt = tick.EventTime
		}
	}
	binding, ok := m.byInstrument[tick.InstrumentID]
	if !ok || marketcalendar.IndexExpiryClosed(tick.EventTime, binding.expiry) {
		return domain.Tick{}, false
	}
	state := m.targets[binding.targetID]
	if state == nil {
		return domain.Tick{}, false
	}

	session := tick.EventTime.In(indiaLocation).Format("2006-01-02")
	if state.session != session {
		state.session = session
		state.current = liquidity{}
		state.next = liquidity{}
	}

	switch tick.InstrumentID {
	case state.currentID:
		state.current = liquidity{
			seen:             true,
			cumulativeVolume: tick.CumulativeVolume,
			openInterest:     tick.OpenInterest,
		}
	case state.nextID:
		state.next = liquidity{
			seen:             true,
			cumulativeVolume: tick.CumulativeVolume,
			openInterest:     tick.OpenInterest,
		}
	}

	if state.activeID == state.currentID && shouldRoll(state.current, state.next) {
		state.activeID = state.nextID
		// Health timestamps refer to the old active contract. On rollover
		// require fresh evidence from the new contract before reporting healthy.
		state.lastActiveFeedAt = time.Time{}
		state.lastVolumeAt = time.Time{}
		state.lastRepairAt = time.Time{}
		state.lastRepairFailed = false
		state.silentReassertions = 0
		state.lastRecoveryAction = ""
	}
	if tick.InstrumentID != state.activeID {
		return domain.Tick{}, false
	}
	if tick.EventTime.After(state.lastActiveFeedAt) {
		state.lastActiveFeedAt = tick.EventTime
		// The active feed answered; a new future outage must again pass
		// through soft reassertion before attempting a hard renewal.
		state.silentReassertions = 0
	}
	if tick.Quantity <= 0 {
		return domain.Tick{}, false
	}
	if tick.EventTime.After(state.lastVolumeAt) {
		state.lastVolumeAt = tick.EventTime
	}

	volumeTick := tick
	volumeTick.InstrumentID = binding.targetID
	volumeTick.Provider = ProxyProvider
	volumeTick.Price = 0
	return volumeTick, true
}

func shouldRoll(current, next liquidity) bool {
	if !current.seen || !next.seen || next.cumulativeVolume <= 0 {
		return false
	}
	if current.cumulativeVolume <= 0 {
		return false
	}
	volumeDominant := next.cumulativeVolume >= current.cumulativeVolume*1.05
	oiSupported := current.openInterest <= 0 ||
		next.openInterest >= current.openInterest*0.80
	return volumeDominant && oiSupported
}

func selectLiveFutures(
	contracts []upstox.FutureContract,
	symbol string,
	today string,
) []upstox.FutureContract {
	var filtered []upstox.FutureContract
	for _, contract := range contracts {
		if !strings.EqualFold(strings.TrimSpace(contract.InstrumentType), "FUT") ||
			contract.Expiry < today ||
			!strings.EqualFold(strings.TrimSpace(contract.UnderlyingSymbol), strings.TrimSpace(symbol)) ||
			strings.TrimSpace(contract.InstrumentKey) == "" {
			continue
		}
		filtered = append(filtered, contract)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Expiry == filtered[j].Expiry {
			return filtered[i].InstrumentKey < filtered[j].InstrumentKey
		}
		return filtered[i].Expiry < filtered[j].Expiry
	})
	if len(filtered) > 2 {
		filtered = filtered[:2]
	}
	return filtered
}

func futuresCalendarID(exchange, fallback string) string {
	switch strings.ToUpper(strings.TrimSpace(exchange)) {
	case "NSE":
		return "NSE_FO"
	case "BSE":
		return "BSE_FO"
	default:
		return fallback
	}
}

func canonicalFutureID(contract upstox.FutureContract, fallbackSymbol string) string {
	exchange := strings.ToUpper(strings.TrimSpace(contract.Exchange))
	if exchange == "" {
		exchange = "NSE"
	}
	symbolValue := strings.ToUpper(strings.TrimSpace(contract.UnderlyingSymbol))
	if symbolValue == "" {
		symbolValue = strings.ToUpper(strings.TrimSpace(fallbackSymbol))
	}
	return fmt.Sprintf("%s:FUT:%s:%s", exchange, symbolValue, contract.Expiry)
}
