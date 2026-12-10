package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/indigiti/QNext/services/market-core/internal/observability"
)

func TestBarsTelemetryCountsOnlyBoundedAggregateRequests(t *testing.T) {
	before := observability.CurrentHTTPBars()
	for _, status := range []int{http.StatusOK, http.StatusBadRequest, http.StatusServiceUnavailable} {
		handler := observeBars(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("fixture"))
		})
		response := httptest.NewRecorder()
		handler(response, httptest.NewRequest(http.MethodGet, "/api/v1/bars?instrument_id=fixture", nil))
		if response.Code != status || response.Body.String() != "fixture" {
			t.Fatal("telemetry changed response")
		}
	}
	after := observability.CurrentHTTPBars()
	if after.Started-before.Started != 3 || after.Completed-before.Completed != 3 ||
		after.ClientErrors-before.ClientErrors != 1 || after.ServerErrors-before.ServerErrors != 1 ||
		after.InFlight != before.InFlight || after.TotalDurationUS < before.TotalDurationUS {
		t.Fatalf("unexpected HTTP bars metrics: before=%+v after=%+v", before, after)
	}
}
