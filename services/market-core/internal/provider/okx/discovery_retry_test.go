package okx

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSwapDiscoveryRetriesServerFailureButNotRateLimit(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.WriteHeader(status)
					return
				}
				_, _ = fmt.Fprint(w, `{"code":"0","data":[{"instId":"XAU-USDT-SWAP","instType":"SWAP","state":"live","ctVal":"0.001","ctValCcy":"XAU","ctType":"linear","settleCcy":"USDT"}]}`)
			}))
			defer server.Close()
			contract, err := (Client{BaseURL: server.URL}).DiscoverXAUSwap(context.Background())
			if status == http.StatusTooManyRequests {
				if err == nil || calls.Load() != 1 {
					t.Fatalf("rate limit retried: %v %d", err, calls.Load())
				}
				return
			}
			if err != nil || calls.Load() != 2 || contract.InstrumentID != SwapInstrumentID {
				t.Fatalf("transient discovery failed: %+v %v %d", contract, err, calls.Load())
			}
		})
	}
}
