package httpapi

import (
	"net/http"
	"strconv"
)

func (s *Server) orderFlow(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	q := r.URL.Query()
	id := q.Get("instrument_id")
	from, e1 := strconv.ParseInt(q.Get("from_ms"), 10, 64)
	to, e2 := strconv.ParseInt(q.Get("to_ms"), 10, 64)
	step, e3 := strconv.ParseInt(q.Get("step_ms"), 10, 64)
	allowed := step == 5000 || step == 15000 || step == 30000 || step == 60000 ||
		step == 120000 || step == 180000 || step == 300000
	if e1 != nil || e2 != nil || e3 != nil || id == "" || len(id) > 128 || from < 0 ||
		to <= from || to-from > 3600000 || !allowed || (to-from)/step > 240 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_orderflow_window"})
		return
	}
	if s.options.OrderFlow == nil || s.options.Symbols == nil {
		writeJSON(w, http.StatusOK, map[string]any{"coverage": "UNAVAILABLE", "bars": []any{}})
		return
	}
	instrument, ok := s.options.Symbols.Instrument(id)
	if ok && !instrument.Synthetic && instrument.Exchange == "OKX" {
		writeJSON(w, http.StatusOK, s.options.OrderFlow.Read(id, from, to, step))
		return
	}
	target := s.options.VolumeAliases[id]
	if target == "" && ok && instrument.AssetClass == "INDEX" {
		target = id
	}
	if ok && target != "" {
		writeJSON(w, http.StatusOK, s.options.OrderFlow.ReadProxy(target, from, to, step))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"coverage": "UNAVAILABLE", "bars": []any{}})
}
