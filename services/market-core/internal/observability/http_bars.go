package observability

import (
	"sync/atomic"
	"time"
)

// Fixed process-wide counters: no instrument, URL, query, or user labels.
// Duration includes the REST handler, not network transfer or chart paint.
type HTTPBarsStats struct {
	Started         uint64 `json:"started"`
	Completed       uint64 `json:"completed"`
	InFlight        int64  `json:"in_flight"`
	ClientErrors    uint64 `json:"client_errors"`
	ServerErrors    uint64 `json:"server_errors"`
	TotalDurationUS uint64 `json:"total_duration_us"`
	MaxDurationUS   uint64 `json:"max_duration_us"`
}

type httpBarsCounters struct {
	started, completed, clientErrors, serverErrors atomic.Uint64
	totalDuration, maxDuration                      atomic.Uint64
	inFlight                                        atomic.Int64
}

var barsHTTP httpBarsCounters

func BeginHTTPBars() {
	barsHTTP.started.Add(1)
	barsHTTP.inFlight.Add(1)
}

func EndHTTPBars(status int, duration time.Duration) {
	if status >= 500 {
		barsHTTP.serverErrors.Add(1)
	} else if status >= 400 {
		barsHTTP.clientErrors.Add(1)
	}
	us := uint64(max(0, duration.Microseconds()))
	barsHTTP.totalDuration.Add(us)
	for old := barsHTTP.maxDuration.Load(); us > old; old = barsHTTP.maxDuration.Load() {
		if barsHTTP.maxDuration.CompareAndSwap(old, us) {
			break
		}
	}
	barsHTTP.completed.Add(1)
	barsHTTP.inFlight.Add(-1)
}

func CurrentHTTPBars() HTTPBarsStats {
	return HTTPBarsStats{
		Started:         barsHTTP.started.Load(),
		Completed:       barsHTTP.completed.Load(),
		InFlight:        barsHTTP.inFlight.Load(),
		ClientErrors:    barsHTTP.clientErrors.Load(),
		ServerErrors:    barsHTTP.serverErrors.Load(),
		TotalDurationUS: barsHTTP.totalDuration.Load(),
		MaxDurationUS:   barsHTTP.maxDuration.Load(),
	}
}
