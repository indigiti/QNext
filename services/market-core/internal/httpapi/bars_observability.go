package httpapi

import (
	"net/http"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/observability"
)

// Only the JSON bars endpoint is wrapped. Never wrap the WebSocket
// upgrader or change response headers, body, or history authority.
type barsStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *barsStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *barsStatusWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func observeBars(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		observability.BeginHTTPBars()
		observed := &barsStatusWriter{ResponseWriter: w}
		defer func() {
			status := observed.status
			if status == 0 {
				status = http.StatusInternalServerError
			}
			observability.EndHTTPBars(status, time.Since(started))
		}()
		handler(observed, r)
	}
}
