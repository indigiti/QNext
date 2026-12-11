package upstox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const instrumentSearchURL = "https://api.upstox.com/v2/instruments/search"

type InstrumentSearchRow struct {
	Name           string `json:"name"`
	Exchange       string `json:"exchange"`
	Segment        string `json:"segment"`
	TradingSymbol  string `json:"trading_symbol"`
	InstrumentKey  string `json:"instrument_key"`
	InstrumentType string `json:"instrument_type"`
}

type InstrumentSearchPage struct {
	PageNumber   int `json:"page_number"`
	TotalPages   int `json:"total_pages"`
	TotalRecords int `json:"total_records"`
}

type InstrumentSearchResult struct {
	Instruments []InstrumentSearchRow `json:"instruments"`
	Page        InstrumentSearchPage  `json:"page"`
	ObservedAt  time.Time             `json:"observed_at"`
}

// Read-only discovery is independent from the runtime symbol registry and
// live subscriptions. Bound request rate, payload and retained metadata.
type InstrumentSearch struct {
	token string
	http  HTTPDoer
	mu    sync.Mutex
	last  time.Time
	key   string
	cache InstrumentSearchResult
}

func NewInstrumentSearch(token string, client HTTPDoer) *InstrumentSearch {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
	}
	return &InstrumentSearch{token: token, http: client}
}

func (s *InstrumentSearch) Search(ctx context.Context, exchange, query string, page int) (any, error) {
	query = strings.TrimSpace(query)
	if (exchange != "NSE" && exchange != "BSE") || len(query) < 2 || len(query) > 50 || page < 1 || page > 10000 || s.token == "" {
		return nil, errors.New("invalid or unavailable instrument discovery")
	}
	if !s.mu.TryLock() {
		return nil, errors.New("instrument discovery busy")
	}
	defer s.mu.Unlock()
	key := exchange + "\x00" + query + "\x00" + strconv.Itoa(page)
	if key == s.key && time.Since(s.cache.ObservedAt) < 30*time.Second {
		return s.cache, nil
	}
	if time.Since(s.last) < time.Second {
		return nil, errors.New("instrument discovery rate limited")
	}
	s.last = time.Now()
	params := url.Values{"query": {query}, "exchanges": {exchange}, "page_number": {strconv.Itoa(page)}, "records": {"20"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, instrumentSearchURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.token)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, errors.New("instrument provider unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("instrument provider rejected search")
	}
	const maxBytes = 512 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return nil, errors.New("instrument response exceeds bound")
	}
	var payload struct {
		Status string                `json:"status"`
		Data   []InstrumentSearchRow `json:"data"`
		Meta   struct {
			Page InstrumentSearchPage `json:"page"`
		} `json:"meta_data"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Status != "success" || len(payload.Data) > 20 ||
		payload.Meta.Page.PageNumber != page || payload.Meta.Page.TotalPages < 0 || payload.Meta.Page.TotalRecords < 0 {
		return nil, errors.New("invalid instrument response")
	}
	rows := make([]InstrumentSearchRow, 0, len(payload.Data))
	seen := make(map[string]bool)
	for _, row := range payload.Data {
		if row.Exchange != exchange || !strings.HasPrefix(row.Segment, exchange+"_") ||
			!strings.HasPrefix(row.InstrumentKey, row.Segment+"|") || len(row.InstrumentKey) > 128 ||
			row.TradingSymbol == "" || len(row.TradingSymbol) > 128 || len(row.Name) > 256 ||
			len(row.InstrumentType) > 32 || seen[row.InstrumentKey] {
			return nil, errors.New("incompatible instrument identity")
		}
		seen[row.InstrumentKey] = true
		rows = append(rows, row)
	}
	s.cache = InstrumentSearchResult{Instruments: rows, Page: payload.Meta.Page, ObservedAt: time.Now().UTC()}
	s.key = key
	return s.cache, nil
}
