package okx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLinearSwapCatalogFiltersAndCaches(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/v5/public/instruments" || r.URL.Query().Get("instType") != "SWAP" {
			t.Error("unexpected metadata request")
		}
		_, _ = w.Write([]byte(`{"code":"0","data":[{"instId":"BTC-USDT-SWAP","instType":"SWAP","state":"live","ctVal":"0.01","ctValCcy":"BTC","ctType":"linear","settleCcy":"USDT"},{"instId":"ETH-USD-SWAP","instType":"SWAP","state":"live","ctVal":"1","ctValCcy":"USD","ctType":"inverse","settleCcy":"ETH"},{"instId":"XAU-USDT-SWAP","instType":"SWAP","state":"live","ctVal":"0.1","ctValCcy":"XAU","ctType":"linear","settleCcy":"USDT"}]}`))
	}))
	defer s.Close()
	catalog := NewLinearSwapCatalog(Client{BaseURL: s.URL, HTTP: s.Client()})
	for i := 0; i < 2; i++ {
		got, err := catalog.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		rows := got.(map[string]any)["instruments"].([]CatalogInstrument)
		if len(rows) != 1 || rows[0].InstrumentID != "OKX:BTC-USDT-SWAP" {
			t.Fatalf("unexpected catalog: %+v", rows)
		}
	}
	if calls != 1 {
		t.Fatalf("expected one metadata request, got %d", calls)
	}
}
