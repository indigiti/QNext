package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/okx"
)

func TestManagedDirectCatalogProviderIsolation(t *testing.T) {
	now := time.Now().UTC()
	for _, unavailable := range []bool{false, true} {
		list := managedDirectCatalog(func(context.Context) (any, error) {
			if unavailable {
				return nil, errors.New("provider unavailable")
			}
			return map[string]any{"discovered_at": now, "instruments": []okx.CatalogInstrument{
				{InstrumentID: "OKX:BTC-USDT-SWAP", ProviderKey: "BTC-USDT-SWAP", Base: "BTC", ContractSize: 0.01},
			}}, nil
		})
		value, err := list(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		catalog := value.(map[string]any)
		rows := catalog["instruments"].([]managedCatalogInstrument)
		providers := catalog["providers"].([]managedCatalogProvider)
		if len(providers) != 2 || providers[1].State != "STAGING" || providers[1].Count != 2 {
			t.Fatalf("missing independent staging evidence: %+v", providers)
		}
		if unavailable {
			if len(rows) != 2 || providers[0].State != "UNAVAILABLE" {
				t.Fatalf("failed discovery erased staging candidates: %+v", catalog)
			}
		} else if len(rows) != 3 || rows[0].Candidate || providers[0].State != "DISCOVERED" ||
			len(rows[0].HistoryTimeframes) != 2 || rows[0].ContractSize != 0.01 {
			t.Fatalf("invalid verified OKX discovery: %+v", catalog)
		}
		for _, row := range rows[len(rows)-2:] {
			if row.Adapter != "bitunix-perpetual" || !row.Candidate || len(row.HistoryTimeframes) != 1 ||
				row.HistoryTimeframes[0] != "1m" || row.ContractSize != 0 {
				t.Fatalf("staging capability overclaimed: %+v", row)
			}
		}
	}
}

func TestManagedCatalogCapabilitiesSurviveDiscoveryFailure(t *testing.T) {
	list := managedDirectCatalog(func(context.Context) (any, error) { return nil, errors.New("offline") })
	raw, err := list(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	providers := raw.(map[string]any)["providers"].([]managedCatalogProvider)
	if providers[0].Discovery != "public_catalog" || len(providers[0].HistoryTimeframes) != 2 ||
		providers[0].State != "UNAVAILABLE" || providers[1].Discovery != "staging_allowlist" ||
		len(providers[1].HistoryTimeframes) != 1 || providers[1].HistoryTimeframes[0] != "1m" {
		t.Fatalf("incorrect declared capability: %+v", providers)
	}
}
