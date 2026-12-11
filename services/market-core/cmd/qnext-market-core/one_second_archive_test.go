package main

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/history"
)

func TestOneSecondArchiveRejectsMissingSession(t *testing.T) {
	store := history.New(t.TempDir())
	result, err := certifyHistoryDay(store, "NSE:NIFTY50", "1s", time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil || result.RetireEligible || result.CanonicalExact || result.BarsSHA256 != "" {
		t.Fatalf("missing session accepted: %+v %v", result, err)
	}
}
