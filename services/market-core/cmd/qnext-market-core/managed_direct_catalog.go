package main

import (
	"context"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/provider/bitunix"
	"github.com/indigiti/QNext/services/market-core/internal/provider/okx"
)

type managedCatalogInstrument struct {
	Adapter           string   `json:"adapter"`
	InstrumentID      string   `json:"instrument_id"`
	ProviderKey       string   `json:"provider_key"`
	Base              string   `json:"base,omitempty"`
	ContractSize      float64  `json:"contract_size,omitempty"`
	Candidate         bool     `json:"candidate,omitempty"`
	HistoryTimeframes []string `json:"history_timeframes"`
}

type managedCatalogProvider struct {
	Adapter  string `json:"adapter"`
	Exchange string `json:"exchange"`
	State    string `json:"state"`
	Count    int    `json:"count"`
}

// Independent discovery status is part of the result. An unavailable OKX
// catalog must not erase the separately implemented Bitunix staging lane.
// No candidate becomes registered or enabled by this read-only operation.
func managedDirectCatalog(listOKX func(context.Context) (any, error)) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		rows := make([]managedCatalogInstrument, 0)
		providers := []managedCatalogProvider{
			{Adapter: "okx-linear-swap", Exchange: "OKX", State: "UNAVAILABLE"},
			{Adapter: "bitunix-perpetual", Exchange: "BITUNIX", State: "STAGING"},
		}
		var discoveredAt time.Time
		if result, err := listOKX(ctx); err == nil {
			if catalog, ok := result.(map[string]any); ok {
				if instruments, ok := catalog["instruments"].([]okx.CatalogInstrument); ok {
					discoveredAt, _ = catalog["discovered_at"].(time.Time)
					providers[0].State, providers[0].Count = "DISCOVERED", len(instruments)
					for _, row := range instruments {
						rows = append(rows, managedCatalogInstrument{Adapter: "okx-linear-swap",
							InstrumentID: row.InstrumentID, ProviderKey: row.ProviderKey, Base: row.Base, ContractSize: row.ContractSize,
							HistoryTimeframes: []string{"5s", "1m"}})
					}
				}
			}
		}
		for _, key := range bitunix.StagingSymbols() {
			rows = append(rows, managedCatalogInstrument{Adapter: "bitunix-perpetual", Candidate: true,
				InstrumentID: "BITUNIX:" + key, ProviderKey: key,
				HistoryTimeframes: []string{"1m"}})
			providers[1].Count++
		}
		return map[string]any{"adapter": "okx-linear-swap", "discovered_at": discoveredAt,
			"instruments": rows, "providers": providers}, nil
	}
}
