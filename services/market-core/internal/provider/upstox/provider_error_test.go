package upstox

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProviderHTTPErrorRetry(t *testing.T) {
	for _, tc := range []struct {
		status int
		header string
		want   time.Duration
	}{
		{429, "90", 90 * time.Second},
		{429, "", time.Minute},
		{401, "", 5 * time.Minute},
		{403, "", 5 * time.Minute},
		{503, "120", 2 * time.Minute},
		{500, "", time.Second},
	} {
		client := OptionContractsClient{
			Endpoint: "https://example.test/option/contract",
			HTTP: optionContractsDoer(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{"Retry-After": []string{tc.header}},
					Body:       io.NopCloser(strings.NewReader("secret-token")),
				}, nil
			}),
		}
		_, err := client.Contracts(context.Background(), "secret-token", "NSE_INDEX|Nifty 50")
		if err == nil || strings.Contains(err.Error(), "secret-token") || ProviderHTTPStatus(err) != tc.status {
			t.Fatalf("unsafe or unclassified error: %v", err)
		}
		if got := ProviderRetryDelay(fmt.Errorf("wrapped: %w", err), time.Second); got != tc.want {
			t.Fatalf("status %d: delay %v, want %v", tc.status, got, tc.want)
		}
	}
}
