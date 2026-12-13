package marketconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNSEOneMinuteWatchlistValidationAndSubscriptionIsolation(t *testing.T) {
	c := Config{
		Timeframes: []string{"1m"},
		NSEOneMinute: []NSEMinuteSymbol{
			{Symbol: "RELIANCE", Name: "Reliance Industries", ProviderKey: "NSE_EQ|INE002A01018"},
			{Symbol: "NIFTY100", Name: "Nifty 100", ProviderKey: "NSE_INDEX|Nifty 100"},
		},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.NSEOneMinute[0].InstrumentID() != "NSE:RELIANCE" ||
		c.NSEOneMinute[1].InstrumentID() != "NSE:NIFTY100" ||
		!c.NSEOneMinute[1].IsIndex() || c.NSEOneMinute[0].IsIndex() {
		t.Fatal("NSE one minute symbol identity not stable")
	}
	for _, key := range c.ProviderKeys() {
		if strings.Contains(key, "INE002A01018") || strings.Contains(key, "Nifty 100") {
			t.Fatal("historical NSE watchlist key leaked into options/futures live subscriptions")
		}
	}

	for _, invalid := range []NSEMinuteSymbol{
		{Symbol: "BAD", Name: "Wrong segment", ProviderKey: "BSE_FO|12345"},
		{Symbol: "BAD", Name: "Empty instrument key", ProviderKey: "NSE_EQ|"},
		{Symbol: "BAD/123", Name: "Invalid ticker", ProviderKey: "NSE_EQ|INE000A01011"},
		{Symbol: "NIFTY", Name: "Duplicate configured market", ProviderKey: "NSE_INDEX|Nifty 50"},
		{Symbol: "RELIANCE", Name: "Duplicate ticker", ProviderKey: "NSE_EQ|INE000A01011"},
		{Symbol: "TCS", Name: "Duplicate provider key", ProviderKey: "NSE_EQ|INE002A01018"},
	} {
		copyConfig := c
		copyConfig.NSEOneMinute = append(append([]NSEMinuteSymbol(nil), c.NSEOneMinute...), invalid)
		if err := copyConfig.Validate(); err == nil {
			t.Fatalf("invalid symbol was accepted: %+v", invalid)
		}
	}
	c.NSEOneMinute = make([]NSEMinuteSymbol, 13)
	if err := c.Validate(); err == nil {
		t.Fatal("unbounded NSE 1m subscription list accepted")
	}
}

func TestIndianMinuteWatchlistExchangeIsolation(t *testing.T) {
	c := Config{Timeframes: []string{"1m"}, NSEOneMinute: []NSEMinuteSymbol{
		{Symbol: "RELIANCE", Name: "Reliance NSE", ProviderKey: "NSE_EQ|INE002A01018"},
		{Symbol: "RELIANCE", Name: "Reliance BSE", ProviderKey: "BSE_EQ|INE002A01018"},
		{Symbol: "BSE100", Name: "BSE 100", ProviderKey: "BSE_INDEX|BSE 100"},
	}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.NSEOneMinute[1].InstrumentID() != "BSE:RELIANCE" || c.NSEOneMinute[2].Exchange() != "BSE" || !c.NSEOneMinute[2].IsIndex() {
		t.Fatal("BSE identity or asset class lost")
	}
	for _, key := range c.ProviderKeys() {
		if key == c.NSEOneMinute[1].ProviderKey || key == c.NSEOneMinute[2].ProviderKey {
			t.Fatal("historical BSE keys leaked into live subscription")
		}
	}
}

func TestMinuteSelectionPreservesDisabledAndLegacyRows(t *testing.T) {
	var c Config
	if err := json.Unmarshal([]byte(`{"timeframes":["1m"],"nse_1m_enabled":true,"nse_1m_symbols":[{"symbol":"RELIANCE","name":"NSE Reliance","provider_key":"NSE_EQ|INE002A01018"},{"symbol":"RELIANCE","name":"BSE Reliance","provider_key":"BSE_EQ|INE002A01018","disabled":true}]}`), &c); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	active := c.ActiveMinuteSymbols("")
	if len(active) != 1 || active[0].InstrumentID() != "NSE:RELIANCE" || len(c.NSEOneMinute) != 2 {
		t.Fatal("disabled symbol lost or selected")
	}
	if len(c.ActiveMinuteSymbols("0")) != 0 {
		t.Fatal("host OFF did not override saved selection")
	}
	active[0].Disabled = true
	if c.NSEOneMinute[0].Disabled {
		t.Fatal("selection mutated saved configuration")
	}
	c.NSEOneMinute[0].Disabled = true
	if len(c.ActiveMinuteSymbols("1")) != 0 {
		t.Fatal("all-disabled list must not activate polling")
	}
	*c.NSEMinuteEnabled = false
	c.NSEOneMinute[1].Disabled = false
	if len(c.ActiveMinuteSymbols("1")) != 0 {
		t.Fatal("global OFF must override individual ON")
	}
}
