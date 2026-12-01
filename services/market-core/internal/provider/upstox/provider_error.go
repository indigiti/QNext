package upstox

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ProviderHTTPError keeps only the operation, status and retry deadline.
// Never store the response body, token or one-time authorization URL.
type ProviderHTTPError struct {
	Operation  string
	StatusCode int
	RetryAfter time.Duration
}

func (e *ProviderHTTPError) Error() string {
	return fmt.Sprintf("%s: unexpected HTTP status %d", e.Operation, e.StatusCode)
}

func providerHTTPError(operation string, response *http.Response, now time.Time) error {
	var delay time.Duration
	raw := strings.TrimSpace(response.Header.Get("Retry-After"))
	if seconds, err := strconv.ParseInt(raw, 10, 32); err == nil && seconds > 0 {
		delay = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(raw); err == nil && at.After(now) {
		delay = at.Sub(now)
	}
	return &ProviderHTTPError{Operation: operation, StatusCode: response.StatusCode, RetryAfter: delay}
}

// ProviderRetryDelay never retries sooner than the server asks. A conservative
// cooldown also applies when the provider omits Retry-After.
func ProviderRetryDelay(err error, fallback time.Duration) time.Duration {
	var response *ProviderHTTPError
	if !errors.As(err, &response) {
		return fallback
	}
	switch response.StatusCode {
	case http.StatusTooManyRequests:
		fallback = max(fallback, time.Minute)
	case http.StatusUnauthorized, http.StatusForbidden:
		fallback = max(fallback, 5*time.Minute)
	}
	return max(fallback, response.RetryAfter)
}

func ProviderHTTPStatus(err error) int {
	var response *ProviderHTTPError
	if errors.As(err, &response) {
		return response.StatusCode
	}
	return 0
}
