package volumeproxy

import (
	"testing"
	"time"
)

func TestDecemberFuturesWatchdogSegmentClose(t *testing.T) {
	at, _ := time.Parse(time.RFC3339, "2026-12-07T15:44:59+05:30")
	spot, _ := time.Parse(time.RFC3339, "2026-12-07T15:29:57+05:30")
	if !inRegularSession(at) || !underlyingWasUsable(spot, at) {
		t.Fatal("watchdog stops before revised close")
	}
	if inRegularSession(at.Add(time.Second)) || underlyingWasUsable(spot, at.Add(time.Second)) {
		t.Fatal("watchdog exceeds revised close")
	}
}
