package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/orderflow"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

type HistoryReader interface {
	LoadRange(instrumentID, timeframe string, from, to time.Time) ([]domain.Bar, error)
}

type LiveBarReader interface {
	LatestBar(instrumentID, timeframe string) (domain.Bar, bool)
}

type Options struct {
	DerivedHistory              HistoryReader
	DirectCatalog               func(context.Context) (any, error)
	InstrumentSearch            func(context.Context, string, string, int) (any, error)
	OrderFlow                   *orderflow.Recent
	Version                     string
	Commit                      string
	StartedAt                   time.Time
	StreamHandler               http.Handler
	LiveBars                    LiveBarReader
	Symbols                     *symbol.Registry
	Calendars                   *marketcalendar.Registry
	ResilienceStatus            func() any
	FeedStatus                  func() any
	HistoricalRepair            func(context.Context, int, []string, string) (any, error)
	HistoricalRepairWithOptions func(context.Context, int, []string, string, bool) (any, error)
	HistoricalRepairStatus      func() any
	Readiness                   func() (bool, []string)
	ChartTimeframes             []string
	VolumeAliases               map[string]string
}

type Server struct {
	history         HistoryReader
	options         Options
	mux             *http.ServeMux
	historyParityMu sync.Mutex
}

type barsResponse struct {
	Bars []barResponse `json:"bars"`
}

type barResponse struct {
	Time              int64          `json:"time"`
	Open              float64        `json:"open"`
	High              float64        `json:"high"`
	Low               float64        `json:"low"`
	Close             float64        `json:"close"`
	Volume            float64        `json:"volume"`
	VolumeSource      string         `json:"volume_source"`
	VolumeStatus      string         `json:"volume_status"`
	Final             bool           `json:"final"`
	Revision          uint32         `json:"revision"`
	Quality           domain.Quality `json:"quality"`
	AuthorityProvider string         `json:"authority_provider"`
}

type symbolsResponse struct {
	Symbols []symbolResponse `json:"symbols"`
}

type symbolResponse struct {
	InstrumentID   string   `json:"instrument_id"`
	Ticker         string   `json:"ticker"`
	Description    string   `json:"description"`
	Type           string   `json:"type"`
	Prefix         string   `json:"prefix"`
	Currency       string   `json:"currency"`
	Timezone       string   `json:"timezone"`
	CalendarID     string   `json:"calendar_id"`
	MarketCategory string   `json:"market_category,omitempty"`
	ProductType    string   `json:"product_type,omitempty"`
	DataMode       string   `json:"data_mode,omitempty"`
	Aliases        []string `json:"aliases,omitempty"`
	Synthetic      bool     `json:"synthetic"`
}

type calendarResponse struct {
	CalendarID string     `json:"calendar_id"`
	Version    string     `json:"version"`
	Timezone   string     `json:"timezone"`
	Session    string     `json:"session"`
	Windows    [][2]int64 `json:"windows"`
}

type timeframesResponse struct {
	Timeframes   []string `json:"timeframes"`
	ServerTimeMS int64    `json:"server_time_ms"`
}

func New(history HistoryReader, options Options) http.Handler {
	if options.StartedAt.IsZero() {
		options.StartedAt = time.Now().UTC()
	}
	server := &Server{
		history: history,
		options: options,
		mux:     http.NewServeMux(),
	}
	server.routes()
	return server.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("/health", s.health)
	s.mux.HandleFunc("/ready", s.ready)
	s.mux.HandleFunc("/version", s.version)
	s.mux.HandleFunc("/api/v1/bars", observeBars(s.bars))
	s.mux.HandleFunc("/api/v1/history-parity", s.historyParity)
	s.mux.HandleFunc("/api/v1/orderflow", s.orderFlow)
	s.mux.HandleFunc("/api/v1/symbols", s.symbols)
	if s.options.DirectCatalog != nil {
		s.mux.HandleFunc("/api/v1/direct-catalog", s.directCatalog)
	}
	if s.options.InstrumentSearch != nil {
		s.mux.HandleFunc("/api/v1/instrument-search", s.instrumentSearch)
	}
	s.mux.HandleFunc("/api/v1/calendar", s.calendar)
	s.mux.HandleFunc("/api/v1/timeframes", s.timeframes)
	s.mux.HandleFunc("/api/v1/5s-health", s.fiveSecondHealth)
	if s.options.ResilienceStatus != nil {
		s.mux.HandleFunc("/api/v1/resilience", s.resilience)
	}
	if s.options.FeedStatus != nil {
		s.mux.HandleFunc("/api/v1/feed-status", s.feedStatus)
	}
	if s.options.HistoricalRepair != nil || s.options.HistoricalRepairWithOptions != nil || s.options.HistoricalRepairStatus != nil {
		s.mux.HandleFunc("/api/v1/history-repair", s.historyRepair)
	}
	if s.options.StreamHandler != nil {
		s.mux.Handle("/api/v1/stream", s.options.StreamHandler)
	}
}

func (s *Server) instrumentSearch(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	query, exchange := strings.TrimSpace(r.URL.Query().Get("q")), r.URL.Query().Get("exchange")
	if err != nil || page < 1 || page > 10000 || len(query) < 2 || len(query) > 50 || (exchange != "NSE" && exchange != "BSE") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_instrument_search"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	result, err := s.options.InstrumentSearch(ctx, exchange, query, page)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "instrument_search_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) directCatalog(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	catalog, err := s.options.DirectCatalog(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "direct_catalog_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, catalog)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if s.options.Readiness == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "reasons": []string{"readiness_not_configured"}})
		return
	}
	if ok, reasons := s.options.Readiness(); !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "reasons": reasons})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"service":    "qnext-market-core",
		"version":    s.options.Version,
		"commit":     s.options.Commit,
		"started_at": s.options.StartedAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) timeframes(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, timeframesResponse{
		Timeframes:   append([]string(nil), s.options.ChartTimeframes...),
		ServerTimeMS: time.Now().UnixMilli(),
	})
}

func (s *Server) feedStatus(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if s.options.FeedStatus == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "feed_status_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.options.FeedStatus())
}

func (s *Server) resilience(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if s.options.ResilienceStatus == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "resilience_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.options.ResilienceStatus())
}

func (s *Server) historyRepair(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if s.options.HistoricalRepairStatus == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "historical_repair_unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, s.options.HistoricalRepairStatus())
	case http.MethodPost:
		if s.options.HistoricalRepair == nil && s.options.HistoricalRepairWithOptions == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "historical_repair_unavailable"})
			return
		}
		var request struct {
			Days         int      `json:"days"`
			Markets      []string `json:"markets,omitempty"`
			Reason       string   `json:"reason,omitempty"`
			IntradayOnly bool     `json:"intraday_only,omitempty"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		if err := decoder.Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
			return
		}
		var result any
		var err error
		if s.options.HistoricalRepairWithOptions != nil {
			result, err = s.options.HistoricalRepairWithOptions(r.Context(), request.Days, request.Markets, request.Reason, request.IntradayOnly)
		} else if request.IntradayOnly {
			writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "intraday_repair_unavailable"})
			return
		} else {
			result, err = s.options.HistoricalRepair(r.Context(), request.Days, request.Markets, request.Reason)
		}
		if err != nil {
			status := http.StatusUnprocessableEntity
			if strings.Contains(err.Error(), "already running") {
				status = http.StatusConflict
			}
			writeJSON(w, status, map[string]any{
				"error":   "historical_repair_failed",
				"message": err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusOK, result)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
	}
}

// maxInteractiveBarsDays protects the public chart/history endpoint, not
// background recovery jobs. Users can page older histories in multiple
// windows without capping QNext's canonical retention. Match the existing
// display resolution classes and keep unknown intervals conservatively bounded.
func maxInteractiveBarsDays(timeframe string) int {
	switch {
	case strings.HasSuffix(timeframe, "s"):
		return 31
	case strings.HasSuffix(timeframe, "m"):
		return 400
	case strings.HasSuffix(timeframe, "h"):
		return 1826
	case timeframe == "1D" || timeframe == "1W" || timeframe == "1M":
		return 7305
	default:
		return 400
	}
}

// chartHistory selects the opt-in read adapter only for chart history and
// volume overlay. The parity diagnostic continues to read persisted data.
func (s *Server) chartHistory() HistoryReader {
	if s.options.DerivedHistory != nil {
		return s.options.DerivedHistory
	}
	return s.history
}

func (s *Server) bars(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if s.history == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "history_unavailable"})
		return
	}

	query := r.URL.Query()
	instrumentID := query.Get("instrument_id")
	timeframe := query.Get("timeframe")
	fromMS, fromOK := parseMilliseconds(query.Get("from_ms"))
	toMS, toOK := parseMilliseconds(query.Get("to_ms"))
	if instrumentID == "" || timeframe == "" || !fromOK || !toOK || fromMS >= toMS {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_query"})
		return
	}
	// Public browser requests must not trigger unbounded on-disk JSONL
	// scans. The response limit caps output, not the time span LoadRange
	// reads, so enforce a timeframe-aware window before touching storage.
	fromTime := time.UnixMilli(fromMS).UTC()
	toTime := time.UnixMilli(toMS).UTC()
	maxDays := maxInteractiveBarsDays(timeframe)
	if toTime.After(fromTime.AddDate(0, 0, maxDays)) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error":    "history_range_too_large",
			"max_days": maxDays,
		})
		return
	}
	limit := 0
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 5000 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_limit"})
			return
		}
		limit = parsed
	}

	history := s.chartHistory()
	var bars []domain.Bar
	var err error
	if recent, ok := history.(interface {
		LoadRecentRange(string, string, time.Time, time.Time, int) ([]domain.Bar, error)
	}); ok && limit > 0 {
		bars, err = recent.LoadRecentRange(instrumentID, timeframe, fromTime, toTime, limit)
	} else {
		bars, err = history.LoadRange(instrumentID, timeframe, fromTime, toTime)
	}
	if err != nil {
		if errors.Is(err, domain.ErrDerivedHistoryUnavailable) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "derived_history_unavailable"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "history_read_failed"})
		return
	}

	if s.options.LiveBars != nil {
		if live, ok := s.options.LiveBars.LatestBar(instrumentID, timeframe); ok &&
			!live.OpenTime.Before(time.UnixMilli(fromMS).UTC()) &&
			live.OpenTime.Before(time.UnixMilli(toMS).UTC()) {
			replaced := false
			for i := range bars {
				if bars[i].OpenTime.Equal(live.OpenTime) {
					// A stale broker snapshot must not hide a durable repair
					// or turn a finalized historical candle back into a forming one.
					// Equal-revision finalized history remains authoritative.
					// A broker snapshot can be older even at the same revision.
					if (live.Revision > bars[i].Revision && (!bars[i].Final || live.Final)) ||
						(live.Revision == bars[i].Revision && !bars[i].Final) {
						bars[i] = live
					}
					replaced = true
					break
				}
			}
			if !replaced {
				// A stale broker snapshot may be older than the returned page.
				// Insert chronologically so pagination cannot promote it to latest.
				i := sort.Search(len(bars), func(i int) bool { return !bars[i].OpenTime.Before(live.OpenTime) })
				bars = append(bars, domain.Bar{})
				copy(bars[i+1:], bars[i:])
				bars[i] = live
			}
		}
	}

	if limit > 0 && len(bars) > limit {
		bars = bars[len(bars)-limit:]
	}
	if sourceID := strings.TrimSpace(s.options.VolumeAliases[instrumentID]); sourceID != "" {
		if limit > 0 {
			// Load proxy volume only for returned price bars. Sparse pages
			// can span months; group at most seven UTC days at a time so
			// the underlying derived-reader budget never hides older volume.
			for i := 0; i < len(bars); {
				start := bars[i].OpenTime
				end := start.UTC().Truncate(24*time.Hour).AddDate(0, 0, 7)
				j := i + 1
				for j < len(bars) && bars[j].OpenTime.Before(end) {
					j++
				}
				s.overlayVolume(bars[i:j], sourceID, timeframe, start.UnixMilli(), bars[j-1].OpenTime.UnixMilli()+1)
				i = j
			}
		} else {
			s.overlayVolume(bars, sourceID, timeframe, fromMS, toMS)
		}
	}

	response := barsResponse{Bars: make([]barResponse, 0, len(bars))}
	for _, bar := range bars {
		response.Bars = append(response.Bars, barResponse{
			Time:              bar.OpenTime.UnixMilli(),
			Open:              bar.Open,
			High:              bar.High,
			Low:               bar.Low,
			Close:             bar.Close,
			Volume:            bar.Volume,
			VolumeSource:      bar.VolumeSource,
			VolumeStatus:      volumeStatus(bar),
			Final:             bar.Final,
			Revision:          bar.Revision,
			Quality:           bar.Quality,
			AuthorityProvider: bar.AuthorityProvider,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) overlayVolume(
	bars []domain.Bar,
	sourceID string,
	timeframe string,
	fromMS int64,
	toMS int64,
) {
	if len(bars) == 0 {
		return
	}
	// Never leak unrelated option-basket volume into the common INDEX/SYN
	// proxy metric, even when historical storage is temporarily unavailable.
	for i := range bars {
		bars[i].Volume = 0
		bars[i].VolumeSource = ""
		bars[i].VolumeStatus = "UNKNOWN"
	}
	var sourceBars []domain.Bar
	if s.history != nil {
		historical, err := s.chartHistory().LoadRange(
			sourceID, timeframe,
			time.UnixMilli(fromMS).UTC(), time.UnixMilli(toMS).UTC(),
		)
		if err == nil {
			sourceBars = historical
		}
	}
	if s.options.LiveBars != nil {
		if live, ok := s.options.LiveBars.LatestBar(sourceID, timeframe); ok &&
			!live.OpenTime.Before(time.UnixMilli(fromMS).UTC()) &&
			live.OpenTime.Before(time.UnixMilli(toMS).UTC()) {
			replaced := false
			for i := range sourceBars {
				if sourceBars[i].OpenTime.Equal(live.OpenTime) {
					if live.Revision > sourceBars[i].Revision ||
						(live.Revision == sourceBars[i].Revision && !sourceBars[i].Final) {
						sourceBars[i] = live
					}
					replaced = true
					break
				}
			}
			if !replaced {
				sourceBars = append(sourceBars, live)
			}
		}
	}

	volumeByOpen := make(map[int64]domain.Bar, len(sourceBars))
	for _, source := range sourceBars {
		volumeByOpen[source.OpenTime.UnixMilli()] = source
	}
	for i := range bars {
		// SYN and SYN+ prices are synthetic; the historical leg basket LTQ
		// is not comparable to futures traded volume. Missing source data
		// must be unknown, never silently substituted with basket activity.
		if source, ok := volumeByOpen[bars[i].OpenTime.UnixMilli()]; ok {
			bars[i].Volume = source.Volume
			bars[i].VolumeSource = source.VolumeSource
			bars[i].VolumeStatus = volumeStatus(source)
		}
	}
}

func volumeStatus(bar domain.Bar) string {
	if bar.VolumeStatus != "" {
		return bar.VolumeStatus
	}
	if bar.VolumeSource == "FUTURES_PROXY" {
		return "OBSERVED"
	}
	return "UNKNOWN"
}

func (s *Server) symbols(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if s.options.Symbols == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "symbols_unavailable"})
		return
	}

	instruments := s.options.Symbols.ListVisible()
	response := symbolsResponse{Symbols: make([]symbolResponse, 0, len(instruments))}
	for _, instrument := range instruments {
		response.Symbols = append(response.Symbols, symbolResponse{
			InstrumentID:   instrument.ID,
			Ticker:         instrument.Symbol,
			Description:    instrument.Name,
			Type:           strings.ToLower(instrument.AssetClass),
			Prefix:         instrument.Exchange,
			Currency:       instrument.Currency,
			Timezone:       instrument.Timezone,
			CalendarID:     instrument.CalendarID,
			MarketCategory: instrument.MarketCategory,
			ProductType:    instrument.ProductType,
			DataMode:       instrument.DataMode,
			Aliases:        instrument.Aliases,
			Synthetic:      instrument.Synthetic,
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) calendar(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if s.options.Symbols == nil || s.options.Calendars == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "calendar_unavailable"})
		return
	}

	query := r.URL.Query()
	instrumentID := query.Get("instrument_id")
	fromMS, fromOK := parseMilliseconds(query.Get("from_ms"))
	toMS, toOK := parseMilliseconds(query.Get("to_ms"))
	session := marketcalendar.Session(strings.ToLower(strings.TrimSpace(query.Get("session"))))
	if session == "" {
		session = marketcalendar.SessionRegular
	}
	if instrumentID == "" || !fromOK || !toOK || fromMS >= toMS {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_query"})
		return
	}

	instrument, ok := s.options.Symbols.Instrument(instrumentID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "instrument_not_found"})
		return
	}
	if instrument.CalendarID == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "calendar_not_configured"})
		return
	}

	windows, definition, err := s.options.Calendars.Windows(
		instrument.CalendarID,
		time.UnixMilli(fromMS).UTC(),
		time.UnixMilli(toMS).UTC(),
		session,
	)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "calendar_range_unavailable",
			"message": err.Error(),
		})
		return
	}

	response := calendarResponse{
		CalendarID: definition.ID,
		Version:    definition.Version,
		Timezone:   definition.Timezone,
		Session:    string(session),
		Windows:    make([][2]int64, 0, len(windows)),
	}
	for _, window := range windows {
		response.Windows = append(response.Windows, [2]int64{
			window.Start.UnixMilli(),
			window.End.UnixMilli(),
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func requireGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	w.Header().Set("Allow", http.MethodGet)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
	return false
}

func parseMilliseconds(value string) (int64, bool) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	return parsed, err == nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
