package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type fakeHistory struct {
	bars []domain.Bar
}

func (f fakeHistory) LoadRange(string, string, time.Time, time.Time) ([]domain.Bar, error) {
	return f.bars, nil
}

func TestBarsEndpoint(t *testing.T) {
	at := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	handler := New(fakeHistory{bars: []domain.Bar{{
		InstrumentID:      "NSE:NIFTY50",
		Timeframe:         "30s",
		OpenTime:          at,
		Open:              25100,
		High:              25105,
		Low:               25099,
		Close:             25101,
		Final:             true,
		Quality:           domain.QualityGood,
		AuthorityProvider: "fixture",
	}}}, Options{Version: "test", Commit: "abc", StartedAt: at})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/bars?instrument_id=NSE%3ANIFTY50&timeframe=30s&from_ms=1790221500000&to_ms=1790221560000", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	var payload barsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Bars) != 1 || payload.Bars[0].Close != 25101 || payload.Bars[0].Time != at.UnixMilli() {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

type keyedHistory struct {
	bars map[string][]domain.Bar
}

func (h keyedHistory) LoadRange(instrumentID, timeframe string, _ time.Time, _ time.Time) ([]domain.Bar, error) {
	return append([]domain.Bar(nil), h.bars[instrumentID+"|"+timeframe]...), nil
}

func TestBarsEndpointOverlaysConfiguredProxyVolume(t *testing.T) {
	at := time.Date(2026, 9, 24, 3, 45, 0, 0, time.UTC)
	history := keyedHistory{bars: map[string][]domain.Bar{
		"QNEXT:NIFTY-SYN+|15s": {{
			InstrumentID: "QNEXT:NIFTY-SYN+",
			Timeframe:    "15s",
			OpenTime:     at,
			Open:         25101,
			High:         25105,
			Low:          25099,
			Close:        25103,
			Volume:       0,
			Final:        true,
			Quality:      domain.QualityGood,
		}},
		"NSE:NIFTY50|15s": {{
			InstrumentID: "NSE:NIFTY50",
			Timeframe:    "15s",
			OpenTime:     at,
			Open:         25098,
			High:         25102,
			Low:          25097,
			Close:        25100,
			Volume:       3770,
			Final:        true,
			Quality:      domain.QualityGood,
		}},
	}}

	handler := New(history, Options{
		VolumeAliases: map[string]string{
			"QNEXT:NIFTY-SYN+": "NSE:NIFTY50",
		},
	})
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/bars?instrument_id=QNEXT%3ANIFTY-SYN%2B&timeframe=15s&from_ms="+
			strconv.FormatInt(at.Add(-time.Minute).UnixMilli(), 10)+
			"&to_ms="+strconv.FormatInt(at.Add(time.Minute).UnixMilli(), 10),
		nil,
	)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	var payload barsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Bars) != 1 {
		t.Fatalf("unexpected bars: %+v", payload.Bars)
	}
	if payload.Bars[0].Volume != 3770 {
		t.Fatalf("expected mirrored NIFTY proxy volume, got %+v", payload.Bars[0])
	}
	if payload.Bars[0].Close != 25103 {
		t.Fatalf("volume overlay changed SYN+ price: %+v", payload.Bars[0])
	}
}

func TestBarsEndpointBoundedHistoryPagination(t *testing.T) {
	base := time.Date(2026, 10, 14, 3, 45, 0, 0, time.UTC)
	bars := make([]domain.Bar, 0, 5)
	for i := 0; i < 5; i++ {
		bars = append(bars, domain.Bar{
			InstrumentID: "QNEXT:NIFTY-SYN+",
			Timeframe:    "15s",
			OpenTime:     base.Add(time.Duration(i) * 15 * time.Second),
			Open:         25000 + float64(i),
			High:         25001 + float64(i),
			Low:          24999 + float64(i),
			Close:        25000 + float64(i),
			Final:        true,
		})
	}
	handler := New(fakeHistory{bars: bars}, Options{})
	path := "/api/v1/bars?instrument_id=QNEXT%3ANIFTY-SYN%2B&timeframe=15s&from_ms=" +
		strconv.FormatInt(base.UnixMilli(), 10) + "&to_ms=" +
		strconv.FormatInt(base.Add(2*time.Minute).UnixMilli(), 10)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"&limit=2", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("bounded history status=%d: %s", response.Code, response.Body.String())
	}
	var payload barsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Bars) != 2 || payload.Bars[0].Time != bars[3].OpenTime.UnixMilli() ||
		payload.Bars[1].Time != bars[4].OpenTime.UnixMilli() {
		t.Fatalf("expected last two SYN+ bars; got %+v", payload.Bars)
	}
	for _, bad := range []string{"0", "-1", "5001", "invalid"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"&limit="+bad, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("limit %s accepted: status=%d", bad, response.Code)
		}
	}
}

func TestBarsEndpointRejectsInvalidQuery(t *testing.T) {
	handler := New(fakeHistory{}, Options{})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/bars", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", response.Code)
	}
}

func TestFeedStatusEndpoint(t *testing.T) {
	handler := New(fakeHistory{}, Options{
		FeedStatus: func() any {
			return map[string]any{
				"live_configured":     true,
				"nifty_instrument_id": "NSE:NIFTY50",
			}
		},
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/feed-status", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["live_configured"] != true || payload["nifty_instrument_id"] != "NSE:NIFTY50" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

type fakeLiveBars struct {
	bar domain.Bar
	ok  bool
}

func (f fakeLiveBars) LatestBar(string, string) (domain.Bar, bool) {
	return f.bar, f.ok
}

func TestBarsEndpointIncludesCurrentFormingBar(t *testing.T) {
	at := time.Date(2026, 9, 25, 8, 30, 0, 0, time.UTC)
	historyBar := domain.Bar{
		InstrumentID: "NSE:NIFTY50",
		Timeframe:    "15s",
		OpenTime:     at.Add(-15 * time.Second),
		Open:         23118,
		High:         23120,
		Low:          23117,
		Close:        23119,
		Final:        true,
		Quality:      domain.QualityGood,
	}
	forming := domain.Bar{
		InstrumentID: "NSE:NIFTY50",
		Timeframe:    "15s",
		OpenTime:     at,
		Open:         23119,
		High:         23124,
		Low:          23118.5,
		Close:        23122.7,
		Final:        false,
		Quality:      domain.QualityGood,
	}

	handler := New(fakeHistory{bars: []domain.Bar{historyBar}}, Options{
		LiveBars: fakeLiveBars{bar: forming, ok: true},
	})
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/bars?instrument_id=NSE%3ANIFTY50&timeframe=15s&from_ms="+
			strconv.FormatInt(at.Add(-time.Minute).UnixMilli(), 10)+
			"&to_ms="+strconv.FormatInt(at.Add(time.Minute).UnixMilli(), 10),
		nil,
	)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	var payload barsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Bars) != 2 {
		t.Fatalf("expected history + forming bar, got %+v", payload.Bars)
	}
	got := payload.Bars[1]
	if got.Time != at.UnixMilli() || got.Close != 23122.7 || got.Final {
		t.Fatalf("unexpected forming bar: %+v", got)
	}
}

func TestHistoricalRepairForwardsIntradayScope(t *testing.T) {
	called := false
	handler := New(fakeHistory{}, Options{
		HistoricalRepairWithOptions: func(_ context.Context, days int, markets []string, reason string, intraday bool) (any, error) {
			called = true
			if days != 7 || len(markets) != 1 || markets[0] != "NIFTY" || reason != "admin_manual" || !intraday {
				t.Fatalf("repair scope lost: %d %v %s %t", days, markets, reason, intraday)
			}
			return map[string]any{"days": days}, nil
		},
	})
	body := strings.NewReader(`{"days":7,"markets":["NIFTY"],"reason":"admin_manual","intraday_only":true}`)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/history-repair", body))
	if response.Code != http.StatusOK || !called {
		t.Fatalf("repair status=%d called=%t body=%s", response.Code, called, response.Body.String())
	}
}

func TestBarsEndpointPreservesDurableCorrectionAgainstStaleLive(t *testing.T) {
	at := time.Date(2026, 9, 25, 8, 30, 0, 0, time.UTC)
	durable := domain.Bar{InstrumentID: "NSE:NIFTY50", Timeframe: "15s", OpenTime: at,
		CloseTime: at.Add(15 * time.Second), Open: 100, High: 105, Low: 99, Close: 104, Final: true, Revision: 2}
	for _, tc := range []struct {
		name     string
		revision uint32
		final    bool
		want     float64
	}{
		{"stale final", 1, true, 104},
		{"equal revision final", 2, true, 104},
		{"forming at same revision", 2, false, 104},
		{"forming at newer revision", 3, false, 104},
		{"newer final", 3, true, 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := durable
			live.Revision, live.Final, live.Close = tc.revision, tc.final, 101
			handler := New(fakeHistory{bars: []domain.Bar{durable}}, Options{LiveBars: fakeLiveBars{bar: live, ok: true}})
			request := httptest.NewRequest(http.MethodGet,
				"/api/v1/bars?instrument_id=NSE%3ANIFTY50&timeframe=15s&from_ms="+
					strconv.FormatInt(at.Add(-time.Minute).UnixMilli(), 10)+"&to_ms="+strconv.FormatInt(at.Add(time.Minute).UnixMilli(), 10), nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			var payload barsResponse
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &payload) != nil ||
				len(payload.Bars) != 1 || payload.Bars[0].Close != tc.want || !payload.Bars[0].Final {
				t.Fatalf("history authority lost: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

type pagedHistoryFixture struct {
	price, source []domain.Bar
	recentCalls   int
	volumeRanges  [][2]time.Time
}

func (h *pagedHistoryFixture) LoadRecentRange(_, _ string, _, _ time.Time, limit int) ([]domain.Bar, error) {
	h.recentCalls++
	return append([]domain.Bar(nil), h.price[len(h.price)-limit:]...), nil
}

func (h *pagedHistoryFixture) LoadRange(id, _ string, from, to time.Time) ([]domain.Bar, error) {
	if id != "NSE:NIFTY50" {
		return nil, nil
	}
	h.volumeRanges = append(h.volumeRanges, [2]time.Time{from, to})
	var result []domain.Bar
	for _, bar := range h.source {
		if !bar.OpenTime.Before(from) && bar.OpenTime.Before(to) {
			result = append(result, bar)
		}
	}
	return result, nil
}

func TestLimitedDerivedEndpointKeepsOldProxyVolumeAndIgnoresStaleBroker(t *testing.T) {
	first := time.Date(2026, 10, 1, 3, 45, 0, 0, time.UTC)
	second := first.AddDate(0, 1, 1)
	h := &pagedHistoryFixture{}
	for i, at := range []time.Time{first, second} {
		bar := domain.Bar{InstrumentID: "QNEXT:NIFTY-SYN+", Timeframe: "5m", OpenTime: at,
			CloseTime: at.Add(5 * time.Minute), Open: 100, High: 102, Low: 99, Close: 101, Final: true}
		h.price = append(h.price, bar)
		bar.InstrumentID = "NSE:NIFTY50"
		bar.Volume = float64(50 + i)
		h.source = append(h.source, bar)
	}
	stale := h.price[0]
	stale.OpenTime = first.Add(-time.Minute)
	stale.CloseTime = stale.OpenTime.Add(5 * time.Minute)
	handler := New(h, Options{DerivedHistory: h, LiveBars: fakeLiveBars{bar: stale, ok: true},
		VolumeAliases: map[string]string{"QNEXT:NIFTY-SYN+": "NSE:NIFTY50"}})
	path := "/api/v1/bars?instrument_id=QNEXT%3ANIFTY-SYN%2B&timeframe=5m&from_ms=" +
		strconv.FormatInt(first.Add(-time.Hour).UnixMilli(), 10) + "&to_ms=" +
		strconv.FormatInt(second.Add(time.Hour).UnixMilli(), 10) + "&limit=2"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	var payload barsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || h.recentCalls != 1 || len(h.volumeRanges) != 2 || len(payload.Bars) != 2 ||
		payload.Bars[0].Time != first.UnixMilli() || payload.Bars[1].Time != second.UnixMilli() ||
		payload.Bars[0].Volume != 50 || payload.Bars[1].Volume != 51 {
		t.Fatalf("limited history/volume lost authority: %d %+v %+v", response.Code, payload, h.volumeRanges)
	}
}
