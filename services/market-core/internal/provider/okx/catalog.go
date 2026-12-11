package okx

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"sync"
	"time"
)

// Metadata discovery does not register symbols, start WebSockets or
// authorize a subscription. Exact contract discovery still runs at startup.
type LinearSwapCatalog struct {
	client Client
	mu     sync.Mutex
	at     time.Time
	rows   []CatalogInstrument
}

type CatalogInstrument struct {
	InstrumentID string  `json:"instrument_id"`
	ProviderKey  string  `json:"provider_key"`
	Base         string  `json:"base"`
	ContractSize float64 `json:"contract_size"`
}

func NewLinearSwapCatalog(client Client) *LinearSwapCatalog {
	return &LinearSwapCatalog{client: client}
}

func (c *LinearSwapCatalog) List(ctx context.Context) (any, error) {
	// At most one remote request in progress. A contended request can retry;
	// never queue arbitrary browser traffic or duplicate provider requests.
	if !c.mu.TryLock() {
		return nil, errors.New("catalog request already running")
	}
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) >= time.Minute {
		var response apiResponse[instrumentInfo]
		if err := c.client.get(ctx, "/api/v5/public/instruments", url.Values{"instType": {"SWAP"}}, &response); err != nil {
			return nil, err
		}
		if response.Code != "0" || len(response.Data) > 10000 {
			return nil, errors.New("invalid or oversized OKX catalog")
		}
		rows := make([]CatalogInstrument, 0, len(response.Data))
		seen := make(map[string]bool)
		for _, item := range response.Data {
			contract, err := validatedLinearSwap(item, item.InstID)
			if err != nil || contract.InstID == SwapProviderID {
				continue
			}
			if seen[contract.InstID] {
				return nil, errors.New("duplicate OKX contract identity")
			}
			seen[contract.InstID] = true
			rows = append(rows, CatalogInstrument{InstrumentID: contract.InstrumentID, ProviderKey: contract.InstID,
				Base: contract.BaseCurrency, ContractSize: contract.ContractValue})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].InstrumentID < rows[j].InstrumentID })
		c.rows, c.at = rows, time.Now().UTC()
	}
	return map[string]any{
		"adapter": "okx-linear-swap", "discovered_at": c.at,
		"instruments": append([]CatalogInstrument{}, c.rows...),
	}, nil
}
