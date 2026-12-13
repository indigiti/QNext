package marketconfig

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
)

var defaultEnabledTimeframes = []string{
	"15s", "30s",
	"1m", "2m", "3m", "5m", "15m", "30m",
	"1h", "1D",
}

var defaultChartTimeframes = []string{
	"15s", "30s",
	"1m", "2m", "3m", "5m", "15m", "30m",
	"1h", "1D",
}

var adminTimeframes = []string{
	"1s", "5s", "15s", "30s",
	"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
	"1h", "2h", "3h", "4h",
	"1D", "1W", "1M",
}

type Config struct {
	Timeframes      []string `json:"timeframes"`
	ChartTimeframes []string `json:"chart_timeframes,omitempty"`
	// Optional exclusions from the global 1s formation lane. 5s/1m remain shared.
	OneSecondDisabled []string       `json:"one_second_disabled,omitempty"`
	Markets           []MarketConfig `json:"markets,omitempty"`
	// NSEOneMinute enables a small, explicitly selected stock/index history
	// watchlist. These entries never activate SYN/SYN+, derivatives or live
	// broker subscriptions; candles are sourced from Upstox 1m history.
	NSEOneMinute     []NSEMinuteSymbol `json:"nse_1m_symbols,omitempty"`
	NSEMinuteEnabled *bool             `json:"nse_1m_enabled,omitempty"`
	ActiveMarkets    []string          `json:"active_markets,omitempty"`

	// Legacy single-market fields are retained for backwards compatibility
	// with already-deployed q1-market.json files.
	Nifty     Instrument      `json:"nifty,omitempty"`
	Synthetic SyntheticConfig `json:"synthetic,omitempty"`
}

// NSEMinuteSymbol uses the real Upstox instrument key from the daily
// instrument master. QNext does not guess an ISIN from a stock ticker.
type NSEMinuteSymbol struct {
	Symbol      string `json:"symbol"`
	Name        string `json:"name"`
	ProviderKey string `json:"provider_key"`
	Disabled    bool   `json:"disabled,omitempty"`
}

// An explicit host disable is a safety override. Otherwise the operator's
// saved selection takes precedence; legacy deployments keep their opt-in.
func (c Config) MinuteWatchlistEnabled(host string) bool {
	host = strings.TrimSpace(host)
	if host == "0" {
		return false
	}
	if c.NSEMinuteEnabled != nil {
		return *c.NSEMinuteEnabled
	}
	return host == "1"
}

// ActiveMinuteSymbols is the shared startup selection for registration and
// polling. Legacy rows without disabled retain their existing behavior.
func (c Config) ActiveMinuteSymbols(host string) []NSEMinuteSymbol {
	if !c.MinuteWatchlistEnabled(host) {
		return nil
	}
	var active []NSEMinuteSymbol
	for _, item := range c.NSEOneMinute {
		if !item.Disabled {
			active = append(active, item)
		}
	}
	return active
}

// Exchange comes from the validated provider key, never from the ticker.
func (s NSEMinuteSymbol) Exchange() string {
	if strings.HasPrefix(s.ProviderKey, "BSE_") {
		return "BSE"
	}
	return "NSE"
}

func (s NSEMinuteSymbol) InstrumentID() string {
	return s.Exchange() + ":" + strings.ToUpper(strings.TrimSpace(s.Symbol))
}

func (s NSEMinuteSymbol) IsIndex() bool {
	return strings.HasPrefix(s.ProviderKey, "NSE_INDEX|") || strings.HasPrefix(s.ProviderKey, "BSE_INDEX|")
}

type MarketConfig struct {
	Symbol     string          `json:"symbol"`
	Name       string          `json:"name"`
	Exchange   string          `json:"exchange"`
	CalendarID string          `json:"calendar_id"`
	Aliases    []string        `json:"aliases,omitempty"`
	Underlying Instrument      `json:"underlying"`
	Synthetic  SyntheticConfig `json:"synthetic"`
}

type Instrument struct {
	InstrumentID string `json:"instrument_id"`
	ProviderKey  string `json:"provider_key"`
}

type SyntheticConfig struct {
	InstrumentID           string         `json:"instrument_id"`
	Version                string         `json:"version"`
	MinimumValidCandidates int            `json:"minimum_valid_candidates"`
	MaxLegAgeMS            int64          `json:"max_leg_age_ms"`
	MaxLegTimeSkewMS       int64          `json:"max_leg_time_skew_ms"`
	Legs                   []Leg          `json:"legs,omitempty"`
	Auto                   *AutoLegConfig `json:"auto,omitempty"`
}

type AutoLegConfig struct {
	StrikeInterval      float64 `json:"strike_interval"`
	ActiveStrikes       int     `json:"active_strikes"`
	WarmStrikes         int     `json:"warm_strikes"`
	ATMHysteresisPoints float64 `json:"atm_hysteresis_points"`
	ATMConfirmationMS   int64   `json:"atm_confirmation_ms"`
}

type Leg struct {
	InstrumentID string  `json:"instrument_id"`
	ProviderKey  string  `json:"provider_key"`
	Strike       float64 `json:"strike"`
	Side         string  `json:"side"`
}

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return Config{}, err
	}
	config.normalizePrimary()
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (c *Config) normalizePrimary() {
	if len(c.Markets) == 0 {
		return
	}
	for _, market := range c.Markets {
		if strings.EqualFold(strings.TrimSpace(market.Symbol), "NIFTY") {
			c.Nifty = market.Underlying
			c.Synthetic = market.Synthetic
			return
		}
	}
	c.Nifty = c.Markets[0].Underlying
	c.Synthetic = c.Markets[0].Synthetic
}

func (c Config) Validate() error {
	if len(c.Timeframes) == 0 {
		return errors.New("at least one timeframe is required")
	}
	allowed := make(map[string]bool, len(ChartTimeframes()))
	for _, timeframe := range ChartTimeframes() {
		allowed[timeframe] = true
	}
	seenTimeframes := make(map[string]bool, len(c.Timeframes))
	hasCanonicalMinute := false
	for _, timeframe := range c.Timeframes {
		timeframe = strings.TrimSpace(timeframe)
		if !allowed[timeframe] {
			return errors.New("timeframes contains an unsupported timeframe")
		}
		if seenTimeframes[timeframe] {
			return errors.New("timeframes must not contain duplicates")
		}
		seenTimeframes[timeframe] = true
		if timeframe == "1m" {
			hasCanonicalMinute = true
		}
	}
	if !hasCanonicalMinute {
		return errors.New("1m is required as the canonical recovery timeframe")
	}

	formation := make(map[string]bool, len(c.Timeframes))
	for _, timeframe := range c.Timeframes {
		formation[strings.TrimSpace(timeframe)] = true
	}
	if len(c.ChartTimeframes) > 0 {
		seenChart := make(map[string]bool, len(c.ChartTimeframes))
		for _, timeframe := range c.ChartTimeframes {
			timeframe = strings.TrimSpace(timeframe)
			if !allowed[timeframe] {
				return errors.New("chart_timeframes contains an unsupported timeframe")
			}
			if seenChart[timeframe] {
				return errors.New("chart_timeframes must not contain duplicates")
			}
			if !formation[timeframe] {
				return errors.New("chart_timeframes must be a subset of candle timeframes")
			}
			seenChart[timeframe] = true
		}
	}

	configuredMarkets := c.configuredMarkets()
	if len(c.ActiveMarkets) > 0 {
		available := make(map[string]bool, len(configuredMarkets))
		for _, market := range configuredMarkets {
			available[strings.ToUpper(strings.TrimSpace(market.Symbol))] = true
		}
		seenActive := make(map[string]bool, len(c.ActiveMarkets))
		for _, symbol := range c.ActiveMarkets {
			key := strings.ToUpper(strings.TrimSpace(symbol))
			if key == "" || !available[key] {
				return errors.New("active_markets contains an unknown market")
			}
			if seenActive[key] {
				return errors.New("active_markets must not contain duplicates")
			}
			seenActive[key] = true
		}
	}

	markets := c.EffectiveMarkets()
	if len(markets) == 0 {
		return errors.New("at least one market is required")
	}

	symbols := make(map[string]bool)
	instrumentIDs := make(map[string]bool)
	providerKeys := make(map[string]bool)
	syntheticIDs := make(map[string]bool)
	for _, market := range markets {
		if err := validateMarket(market); err != nil {
			return err
		}
		symbol := strings.ToUpper(strings.TrimSpace(market.Symbol))
		if symbols[symbol] {
			return errors.New("market symbols must be unique")
		}
		symbols[symbol] = true

		if instrumentIDs[market.Underlying.InstrumentID] {
			return errors.New("underlying instrument IDs must be unique")
		}
		instrumentIDs[market.Underlying.InstrumentID] = true

		if providerKeys[market.Underlying.ProviderKey] {
			return errors.New("underlying provider keys must be unique")
		}
		providerKeys[market.Underlying.ProviderKey] = true

		if syntheticIDs[market.Synthetic.InstrumentID] {
			return errors.New("synthetic instrument IDs must be unique")
		}
		syntheticIDs[market.Synthetic.InstrumentID] = true
	}
	if err := c.validateOneSecondDisabled(); err != nil {
		return err
	}
	if err := c.validateNSEMinuteSymbols(); err != nil {
		return err
	}
	return nil
}

// Keep historical-only NSE selections isolated from the derivatives-backed
// market list and block ambiguous duplicate IDs/provider keys.
func (c Config) validateNSEMinuteSymbols() error {
	if len(c.NSEOneMinute) > 12 {
		return errors.New("nse_1m_symbols is limited to 12 selected NSE/BSE instruments")
	}
	seenID := make(map[string]bool)
	seenKey := make(map[string]bool)
	for _, market := range c.configuredMarkets() {
		seenID[strings.ToUpper(market.Underlying.InstrumentID)] = true
		seenKey[market.Underlying.ProviderKey] = true
	}
	for _, item := range c.NSEOneMinute {
		symbol := strings.ToUpper(strings.TrimSpace(item.Symbol))
		key := strings.TrimSpace(item.ProviderKey)
		if symbol == "" || len(symbol) > 32 || strings.TrimSpace(item.Name) == "" || len(item.Name) > 120 {
			return errors.New("nse_1m_symbols requires a short symbol and display name")
		}
		for _, ch := range symbol {
			if !(ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.' || ch == '&') {
				return errors.New("nse_1m_symbols contains an invalid stock ticker")
			}
		}
		if !(strings.HasPrefix(key, "NSE_EQ|") || strings.HasPrefix(key, "NSE_INDEX|") ||
			strings.HasPrefix(key, "BSE_EQ|") || strings.HasPrefix(key, "BSE_INDEX|")) ||
			len(strings.TrimSpace(strings.SplitN(key, "|", 2)[1])) == 0 {
			return errors.New("nse_1m_symbols accepts only genuine NSE/BSE equity or index Upstox instrument keys")
		}
		id := item.InstrumentID()
		if seenID[id] || seenKey[key] {
			return errors.New("nse_1m_symbols contains a duplicate configured instrument ID or provider key")
		}
		seenID[id] = true
		seenKey[key] = true
	}
	return nil
}

func validateMarket(m MarketConfig) error {
	if strings.TrimSpace(m.Symbol) == "" ||
		strings.TrimSpace(m.Name) == "" ||
		strings.TrimSpace(m.Exchange) == "" ||
		strings.TrimSpace(m.CalendarID) == "" {
		return errors.New("market symbol, name, exchange, and calendar_id are required")
	}
	if m.Underlying.InstrumentID == "" || m.Underlying.ProviderKey == "" {
		return errors.New("market underlying instrument_id and provider_key are required")
	}
	return validateSynthetic(m.Synthetic)
}

func validateSynthetic(s SyntheticConfig) error {
	if s.InstrumentID == "" || s.Version == "" {
		return errors.New("synthetic instrument_id and version are required")
	}
	if s.MinimumValidCandidates <= 0 {
		return errors.New("minimum_valid_candidates must be positive")
	}
	if s.MaxLegAgeMS <= 0 || s.MaxLegTimeSkewMS <= 0 {
		return errors.New("synthetic leg age and time-skew limits must be positive")
	}

	if s.Auto != nil {
		if len(s.Legs) != 0 {
			return errors.New("synthetic auto mode cannot also define fixed legs")
		}
		return validateAuto(s)
	}
	return validateFixedLegs(s)
}

func validateAuto(s SyntheticConfig) error {
	auto := s.Auto
	if auto == nil {
		return errors.New("auto leg configuration is required")
	}
	if auto.StrikeInterval <= 0 {
		return errors.New("auto strike_interval must be positive")
	}
	if auto.ActiveStrikes < 3 || auto.ActiveStrikes%2 == 0 {
		return errors.New("auto active_strikes must be odd and at least 3")
	}
	if auto.WarmStrikes < auto.ActiveStrikes || auto.WarmStrikes%2 == 0 {
		return errors.New("auto warm_strikes must be odd and no smaller than active_strikes")
	}
	if auto.ATMHysteresisPoints < 0 || auto.ATMHysteresisPoints >= auto.StrikeInterval/2 {
		return errors.New("auto ATM hysteresis must be non-negative and below half the strike interval")
	}
	if auto.ATMConfirmationMS < 0 {
		return errors.New("auto ATM confirmation cannot be negative")
	}
	if s.MinimumValidCandidates > auto.ActiveStrikes {
		return errors.New("minimum_valid_candidates cannot exceed auto active_strikes")
	}
	return nil
}

func validateFixedLegs(s SyntheticConfig) error {
	if len(s.Legs) != 10 {
		return errors.New("fixed synthetic requires exactly ten option legs")
	}

	type strikeSides struct {
		call bool
		put  bool
	}
	strikes := make(map[float64]*strikeSides)
	instruments := make(map[string]bool)
	providerKeys := make(map[string]bool)
	for _, leg := range s.Legs {
		if leg.InstrumentID == "" || leg.ProviderKey == "" || leg.Strike <= 0 {
			return errors.New("synthetic legs require instrument_id, provider_key, and positive strike")
		}
		if instruments[leg.InstrumentID] || providerKeys[leg.ProviderKey] {
			return errors.New("synthetic leg instruments/provider keys must be unique")
		}
		instruments[leg.InstrumentID] = true
		providerKeys[leg.ProviderKey] = true

		side := strings.ToUpper(strings.TrimSpace(leg.Side))
		pair := strikes[leg.Strike]
		if pair == nil {
			pair = &strikeSides{}
			strikes[leg.Strike] = pair
		}
		switch side {
		case "CALL":
			if pair.call {
				return errors.New("duplicate call leg for strike")
			}
			pair.call = true
		case "PUT":
			if pair.put {
				return errors.New("duplicate put leg for strike")
			}
			pair.put = true
		default:
			return errors.New("synthetic leg side must be CALL or PUT")
		}
	}
	if len(strikes) != 5 {
		return errors.New("fixed synthetic requires exactly five strikes")
	}
	for _, pair := range strikes {
		if !pair.call || !pair.put {
			return errors.New("every synthetic strike requires call and put legs")
		}
	}
	return nil
}

func (c Config) EffectiveMarkets() []MarketConfig {
	markets := c.configuredMarkets()
	if len(c.ActiveMarkets) == 0 {
		return markets
	}

	active := make(map[string]bool, len(c.ActiveMarkets))
	for _, symbol := range c.ActiveMarkets {
		active[strings.ToUpper(strings.TrimSpace(symbol))] = true
	}

	result := make([]MarketConfig, 0, len(markets))
	for _, market := range markets {
		if active[strings.ToUpper(strings.TrimSpace(market.Symbol))] {
			result = append(result, market)
		}
	}
	return result
}

func (c Config) configuredMarkets() []MarketConfig {
	if len(c.Markets) > 0 {
		result := make([]MarketConfig, len(c.Markets))
		copy(result, c.Markets)
		return result
	}

	markets := DefaultMarkets()
	if c.Nifty.InstrumentID != "" || c.Nifty.ProviderKey != "" {
		markets[0].Underlying = c.Nifty
	}
	if c.Synthetic.InstrumentID != "" || c.Synthetic.Version != "" {
		markets[0].Synthetic = c.Synthetic
	}
	return markets
}

func DefaultMarkets() []MarketConfig {
	return []MarketConfig{
		defaultMarket(
			"NIFTY",
			"Nifty 50",
			"NSE",
			"NSE_EQ",
			[]string{"NIFTY 50"},
			"NSE:NIFTY50",
			"NSE_INDEX|Nifty 50",
			"QNEXT:NIFTY-SYN",
			"nifty-syn-v2",
			50,
			5,
		),
		defaultMarket(
			"BANKNIFTY",
			"Nifty Bank",
			"NSE",
			"NSE_EQ",
			[]string{"NIFTY BANK", "BANK NIFTY"},
			"NSE:BANKNIFTY",
			"NSE_INDEX|Nifty Bank",
			"QNEXT:BANKNIFTY-SYN",
			"banknifty-syn-v1",
			100,
			10,
		),
		defaultMarket(
			"MIDCPNIFTY",
			"Nifty Midcap Select",
			"NSE",
			"NSE_EQ",
			[]string{"NIFTY MID SELECT", "MIDCAP NIFTY"},
			"NSE:MIDCPNIFTY",
			"NSE_INDEX|NIFTY MID SELECT",
			"QNEXT:MIDCPNIFTY-SYN",
			"midcpnifty-syn-v1",
			25,
			2.5,
		),
		defaultMarket(
			"FINNIFTY",
			"Nifty Financial Services",
			"NSE",
			"NSE_EQ",
			[]string{"NIFTY FIN SERVICE", "FIN NIFTY"},
			"NSE:FINNIFTY",
			"NSE_INDEX|Nifty Fin Service",
			"QNEXT:FINNIFTY-SYN",
			"finnifty-syn-v1",
			50,
			5,
		),
		defaultMarket(
			"SENSEX",
			"S&P BSE Sensex",
			"BSE",
			"BSE_EQ",
			[]string{"BSE SENSEX", "BSX"},
			"BSE:SENSEX",
			"BSE_INDEX|SENSEX",
			"QNEXT:SENSEX-SYN",
			"sensex-syn-v1",
			100,
			10,
		),
		defaultMarket(
			"BANKEX",
			"S&P BSE Bankex",
			"BSE",
			"BSE_EQ",
			[]string{"BSE BANKEX", "BKX"},
			"BSE:BANKEX",
			"BSE_INDEX|BANKEX",
			"QNEXT:BANKEX-SYN",
			"bankex-syn-v1",
			100,
			10,
		),
	}
}

func defaultMarket(
	symbol string,
	name string,
	exchange string,
	calendarID string,
	aliases []string,
	instrumentID string,
	providerKey string,
	syntheticID string,
	version string,
	strikeInterval float64,
	hysteresis float64,
) MarketConfig {
	return MarketConfig{
		Symbol:     symbol,
		Name:       name,
		Exchange:   exchange,
		CalendarID: calendarID,
		Aliases:    aliases,
		Underlying: Instrument{
			InstrumentID: instrumentID,
			ProviderKey:  providerKey,
		},
		Synthetic: SyntheticConfig{
			InstrumentID:           syntheticID,
			Version:                version,
			MinimumValidCandidates: 3,
			MaxLegAgeMS:            2000,
			MaxLegTimeSkewMS:       1000,
			Auto: &AutoLegConfig{
				StrikeInterval:      strikeInterval,
				ActiveStrikes:       5,
				WarmStrikes:         7,
				ATMHysteresisPoints: hysteresis,
				ATMConfirmationMS:   750,
			},
		},
	}
}

func ChartTimeframes() []string {
	return []string{
		"1s", "5s", "10s", "15s", "30s", "45s",
		"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
		"1h", "2h", "3h", "4h",
		"1D", "1W",
		"1M", "3M", "6M", "12M",
	}
}

func DefaultEnabledTimeframes() []string {
	return append([]string(nil), defaultEnabledTimeframes...)
}

func DefaultChartTimeframes() []string {
	return append([]string(nil), defaultChartTimeframes...)
}

func (c Config) EffectiveChartTimeframes() []string {
	formation := make(map[string]bool, len(c.Timeframes))
	for _, timeframe := range c.Timeframes {
		formation[strings.TrimSpace(timeframe)] = true
	}

	source := c.ChartTimeframes
	if len(source) == 0 {
		source = defaultChartTimeframes
	}

	result := make([]string, 0, len(source))
	for _, timeframe := range source {
		timeframe = strings.TrimSpace(timeframe)
		if formation[timeframe] {
			result = append(result, timeframe)
		}
	}
	if len(result) == 0 && formation["1m"] {
		return []string{"1m"}
	}
	return result
}

func AdminTimeframes() []string {
	return append([]string(nil), adminTimeframes...)
}

func (c Config) AutoLegsEnabled() bool {
	for _, market := range c.EffectiveMarkets() {
		if market.Synthetic.Auto != nil {
			return true
		}
	}
	return false
}

func (c Config) ProviderKeys() []string {
	var keys []string
	for _, market := range c.EffectiveMarkets() {
		keys = append(keys, market.Underlying.ProviderKey)
		if market.Synthetic.Auto == nil {
			for _, leg := range market.Synthetic.Legs {
				keys = append(keys, leg.ProviderKey)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

func (c Config) RecoverableTimeframes() []string {
	for _, timeframe := range c.Timeframes {
		if timeframe == "1m" {
			return []string{"1m"}
		}
	}
	return nil
}
