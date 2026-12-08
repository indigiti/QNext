package httpapi

import (
	"net"
	"net/http"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

// historyParity is a loopback-only, read-only diagnostic. It is intentionally
// absent from the public workspace proxy and never changes stored history.
func (s *Server) historyParity(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "loopback_required"})
		return
	}
	if s.history == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "history_unavailable"})
		return
	}
	query := r.URL.Query()
	id, target := query.Get("instrument_id"), query.Get("timeframe")
	sourceTF, supported := pipeline.HistoricalSourceTimeframe(target)
	day, err := time.Parse("2006-01-02", query.Get("utc_day"))
	if err != nil || !supported || len(id) == 0 || len(id) > 128 ||
		!day.Before(time.Now().UTC().Truncate(24*time.Hour)) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "closed_utc_day_and_supported_timeframe_required"})
		return
	}
	if !s.historyParityMu.TryLock() {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "history_audit_busy"})
		return
	}
	defer s.historyParityMu.Unlock()
	end := day.AddDate(0, 0, 1)
	source, err := s.history.LoadRange(id, sourceTF, day, end)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "canonical_source_read_failed"})
		return
	}
	existing, err := s.history.LoadRange(id, target, day, end)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "existing_history_read_failed"})
		return
	}
	report, err := pipeline.AuditHistoricalIntraday(id, target, source, existing, candle.New("history-audit"))
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instrument_id": id, "utc_day": day.Format("2006-01-02"),
		"report": report, "deletion_authorized": false,
		"notice": "Stored history remains authoritative; matching observed buckets does not prove full exchange-session coverage.",
	})
}
