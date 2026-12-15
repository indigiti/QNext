package main

import (
	"context"
	"fmt"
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
	Adapter           string   `json:"adapter"`
	Exchange          string   `json:"exchange"`
	State             string   `json:"state"`
	Count             int      `json:"count"`
	HistoryTimeframes []string `json:"history_timeframes"`
	Discovery         string   `json:"discovery"`
}

// Every source exposes its own discovery and history capability. A failed
// source must never suppress the independent sources or start ingestion.
type managedCatalogSource struct {
	provider managedCatalogProvider
	list     func(context.Context) ([]managedCatalogInstrument, time.Time, error)
}

func combineManagedCatalog(sources []managedCatalogSource) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		rows := make([]managedCatalogInstrument, 0)
		providers := make([]managedCatalogProvider, 0, len(sources))
		var discoveredAt time.Time
		for _, source := range sources {
			provider := source.provider
			found, at, err := source.list(ctx)
			if err != nil {
				provider.State = "UNAVAILABLE"
			} else {
				provider.Count = len(found)
				rows = append(rows, found...)
				if at.After(discoveredAt) {
					discoveredAt = at
				}
			}
			providers = append(providers, provider)
		}
		return map[string]any{"adapter": "okx-linear-swap", "discovered_at": discoveredAt,
			"instruments": rows, "providers": providers}, nil
	}
}

func managedDirectCatalog(listOKX func(context.Context) (any, error)) func(context.Context) (any, error) {
	return combineManagedCatalog([]managedCatalogSource{
		{
			provider: managedCatalogProvider{Adapter: "okx-linear-swap", Exchange: "OKX", State: "DISCOVERED",
				HistoryTimeframes: []string{"5s", "1m"}, Discovery: "public_catalog"},
			list: func(ctx context.Context) ([]managedCatalogInstrument, time.Time, error) {
				result, err := listOKX(ctx)
				if err != nil {
					return nil, time.Time{}, err
				}
				catalog, ok := result.(map[string]any)
				instruments, valid := catalog["instruments"].([]okx.CatalogInstrument)
				if !ok || !valid {
					return nil, time.Time{}, fmt.Errorf("invalid OKX discovery response")
				}
				at, _ := catalog["discovered_at"].(time.Time)
				rows := make([]managedCatalogInstrument, 0, len(instruments))
				for _, row := range instruments {
					rows = append(rows, managedCatalogInstrument{Adapter: "okx-linear-swap",
						InstrumentID: row.InstrumentID, ProviderKey: row.ProviderKey, Base: row.Base, ContractSize: row.ContractSize,
						HistoryTimeframes: []string{"5s", "1m"}})
				}
				return rows, at, nil
			},
		},
		{
			provider: managedCatalogProvider{Adapter: "bitunix-perpetual", Exchange: "BITUNIX", State: "STAGING",
				HistoryTimeframes: []string{"1m"}, Discovery: "staging_allowlist"},
			list: func(context.Context) ([]managedCatalogInstrument, time.Time, error) {
				rows := make([]managedCatalogInstrument, 0)
				for _, key := range bitunix.StagingSymbols() {
					rows = append(rows, managedCatalogInstrument{Adapter: "bitunix-perpetual", Candidate: true,
						InstrumentID: "BITUNIX:" + key, ProviderKey: key, HistoryTimeframes: []string{"1m"}})
				}
				return rows, time.Time{}, nil
			},
		},
	})
}
