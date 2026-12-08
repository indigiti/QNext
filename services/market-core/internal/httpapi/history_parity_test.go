package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type parityHistoryReader struct {
	calls int
}

func (p *parityHistoryReader) LoadRange(_ string, _ string, from, to time.Time) ([]domain.Bar, error) {
	p.calls++
	if to.Sub(from) != 24*time.Hour {
		panic("audit must load exactly one UTC day")
	}
	return nil, nil
}

func TestHistoryParityLoopbackAndClosedDay(t *testing.T) {
	reader := &parityHistoryReader{}
	handler := New(reader, Options{})
	const path = "/api/v1/history-parity?instrument_id=QNEXT:NIFTY-SYN%2B&timeframe=15s&utc_day=2026-11-30"
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = "192.0.2.1:1234"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || reader.calls != 0 {
		t.Fatal("non-loopback audit was accepted")
	}
	request = httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = "127.0.0.1:1234"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || reader.calls != 2 {
		t.Fatalf("unexpected audit response: %d %s", response.Code, response.Body.String())
	}
	var body struct {
		DeletionAuthorized bool `json:"deletion_authorized"`
		Report             struct {
			Parity bool `json:"parity"`
		} `json:"report"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.DeletionAuthorized || body.Report.Parity {
		t.Fatal("empty history must not authorize deletion")
	}
}
