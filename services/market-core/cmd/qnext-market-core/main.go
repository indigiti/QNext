package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/autolegs"
	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/capture"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/feedstatus"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/httpapi"
	"github.com/indigiti/QNext/services/market-core/internal/integrity"
	"github.com/indigiti/QNext/services/market-core/internal/liveaudit"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/marketconfig"
	"github.com/indigiti/QNext/services/market-core/internal/observability"
	"github.com/indigiti/QNext/services/market-core/internal/orderflow"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
	"github.com/indigiti/QNext/services/market-core/internal/provider/dhan"
	"github.com/indigiti/QNext/services/market-core/internal/provider/directfeed"
	"github.com/indigiti/QNext/services/market-core/internal/provider/okx"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
	"github.com/indigiti/QNext/services/market-core/internal/research"
	"github.com/indigiti/QNext/services/market-core/internal/resilience"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
	qruntime "github.com/indigiti/QNext/services/market-core/internal/runtime"
	"github.com/indigiti/QNext/services/market-core/internal/stream"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
	"github.com/indigiti/QNext/services/market-core/internal/synthetic"
	"github.com/indigiti/QNext/services/market-core/internal/volumeledger"
	"github.com/indigiti/QNext/services/market-core/internal/volumeproxy"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--audit-canonical-day" {
		if err := canonicalAuditCLI(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--certify-history-day" {
		if err := historyCertificationCLI(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := startLocalProfiling(ctx); err != nil {
		log.Fatalf("initialize local profiling: %v", err)
	}

	addr := env("QNEXT_HTTP_ADDR", "127.0.0.1:18080")
	storageRoot := env("QNEXT_STORAGE_ROOT", "./storage")
	started := time.Now().UTC()
	optionRecording := "1s+15s"
	switch len(research.OptionSnapshotIntervals()) {
	case 0:
		optionRecording = "off"
	case 1:
		optionRecording = "15s"
	}

	// Raw frame retention is independent of candle formation and history replay.
	// 0 disables cleanup; malformed values fail closed without stopping Market Core.
	retentionDays := capture.DefaultRawRetentionDays
	if value := strings.TrimSpace(os.Getenv("QNEXT_RAW_RETENTION_DAYS")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 || parsed > 3650 {
			log.Printf("invalid QNEXT_RAW_RETENTION_DAYS value; automatic raw cleanup disabled")
			retentionDays = 0
		} else {
			retentionDays = parsed
		}
	}
	rawRetention := capture.NewRawRetention(storageRoot, retentionDays)
	go rawRetention.Run(ctx, func(stats capture.RawRetentionResult, err error) {
		if err != nil {
			log.Printf("raw frame retention sweep error: %v", err)
		} else if stats.DeletedFiles > 0 || stats.Incomplete {
			log.Printf("raw frame retention cutoff=%s deleted=%d reclaimed_bytes=%d incomplete=%t",
				stats.CutoffDate, stats.DeletedFiles, stats.ReclaimedBytes, stats.Incomplete)
		}
	})

	var config *marketconfig.Config
	var accessToken string
	marketConfigPath := strings.TrimSpace(os.Getenv("QNEXT_MARKET_CONFIG"))
	if configPath := marketConfigPath; configPath != "" {
		loaded, err := marketconfig.Load(configPath)
		if err != nil {
			log.Fatalf("load QNext market config: %v", err)
		}
		loaded, err = loaded.WithStorageRecordingProfile(storageRoot, os.Getenv("QNEXT_CANONICAL_RECORDING_PROFILE") == "1")
		if err != nil {
			log.Fatalf("canonical recording profile: %v", err)
		}
		config = &loaded
		policyPath := filepath.Join(filepath.Dir(configPath), "session-policy.json")
		if err := marketcalendar.LoadOptionalPolicy(policyPath); err != nil {
			log.Fatalf("load market session policy: %v", err)
		}
		go marketcalendar.RunPolicyReload(ctx, policyPath, func(err error) {
			log.Printf("market session policy reload rejected: %v", err)
		})
		accessToken = strings.TrimSpace(os.Getenv("UPSTOX_ACCESS_TOKEN"))
		if accessToken == "" {
			log.Fatal("UPSTOX_ACCESS_TOKEN is required when QNEXT_MARKET_CONFIG is set")
		}
	}

	var gapRecoveryTracker *upstox.GapRecoveryTracker
	if config != nil {
		gapRecoveryTracker = upstox.NewGapRecoveryTracker(
			config.RecoverableTimeframes(),
			nonExactRecoveryTimeframes(config.Timeframes),
		)
	} else {
		gapRecoveryTracker = upstox.NewGapRecoveryTracker(nil, nil)
	}

	registry, err := buildRegistry(config)
	if err != nil {
		log.Fatalf("build symbol registry: %v", err)
	}
	calendars := marketcalendar.DefaultRegistry()
	okxRequested, okxRecord1s, okxSettingErr := okxMarketRecording(marketConfigPath, "okx-xauusd.json", "QNEXT_OKX_XAUUSD")
	swapRequested, swapRecord1s, swapSettingErr := okxMarketRecording(marketConfigPath, "okx-xauusdt.json", "QNEXT_OKX_XAUUSDT")
	okxConfigError, swapConfigError := "", ""
	if okxSettingErr != nil {
		okxConfigError = okxSettingErr.Error()
	}
	if swapSettingErr != nil {
		swapConfigError = swapSettingErr.Error()
	}
	specs := []directfeed.Spec{
		{Adapter: "okx-xperp", InstrumentID: okx.InstrumentID, Enabled: okxRequested, Record1s: okxRecord1s},
		{Adapter: "okx-linear-swap", InstrumentID: okx.SwapInstrumentID, ProviderKey: okx.SwapProviderID, Enabled: swapRequested, Record1s: swapRecord1s},
	}
	directPath, directSource, directPathID := managedDirectConfig(marketConfigPath, os.Getenv("QNEXT_DIRECT_FEEDS_CONFIG"))
	additional, directConfigErr := configuredDirectFeeds(directPath, okx.InstrumentID, okx.SwapInstrumentID)
	if directSource == "admin" && errors.Is(directConfigErr, os.ErrNotExist) {
		directConfigErr = nil
	}
	directCatalog := okx.NewLinearSwapCatalog(okx.Client{})
	instrumentSearch := upstox.NewInstrumentSearch(accessToken, nil)
	directConfigError := ""
	if directConfigErr != nil {
		directConfigError = directConfigErr.Error()
		log.Printf("additional direct feeds disabled: %v", directConfigErr)
	}
	specs = append(specs, additional...)
	directStates := prepareDirectFeeds(ctx, newDirectAdapters(okx.Client{}), registry, calendars, specs)
	if okxConfigError == "" {
		okxConfigError = directStates[0].Error
	}
	if swapConfigError == "" {
		swapConfigError = directStates[1].Error
	}

	resilienceMetrics := resilience.NewMetrics()
	var resilienceConfig *resilience.Config
	var dhanClientID string
	var dhanAccessToken string
	if resiliencePath := strings.TrimSpace(os.Getenv("QNEXT_RESILIENCE_CONFIG")); resiliencePath != "" {
		if config == nil {
			log.Fatal("QNEXT_MARKET_CONFIG is required when QNEXT_RESILIENCE_CONFIG is set")
		}
		loaded, err := resilience.Load(resiliencePath)
		if err != nil {
			log.Fatalf("load QNext resilience config: %v", err)
		}
		if err := registerDhanMappings(*config, loaded, registry); err != nil {
			log.Fatalf("register Dhan resilience mappings: %v", err)
		}
		dhanClientID = strings.TrimSpace(os.Getenv("DHAN_CLIENT_ID"))
		dhanAccessToken = strings.TrimSpace(os.Getenv("DHAN_ACCESS_TOKEN"))
		if dhanClientID == "" || dhanAccessToken == "" {
			log.Fatal("DHAN_CLIENT_ID and DHAN_ACCESS_TOKEN are required when QNEXT_RESILIENCE_CONFIG is set")
		}
		resilienceConfig = &loaded
	}

	store := history.New(storageRoot)
	if os.Getenv("QNEXT_BOUNDED_CURRENT_DAY_CACHE") == "1" {
		store.EnableCurrentDayCacheBudget(65536, 128)
	}
	store.EnablePersistentSecondIndex(os.Getenv("QNEXT_PERSISTENT_SECOND_INDEX") == "1")
	store.EnableCanonicalWriteAudit()
	store.ConfigureRetiredReconstruction(pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	dependencyRequested, from, dependencyErr := retention.DependencyCutover(storageRoot)
	if dependencyRequested {
		err := dependencyErr
		ids, utcIDs := make(map[string]bool), make(map[string]bool)
		if config != nil {
			for _, market := range config.EffectiveMarkets() {
				ids[market.Underlying.InstrumentID] = true
				ids[market.Synthetic.InstrumentID] = true
				if strings.EqualFold(market.Symbol, env("QNEXT_DATA_COLLECTOR_MARKET", "NIFTY")) {
					ids[env("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:"+market.Symbol+"-SYN+")] = true
				}
			}
		}
		for _, state := range directStates {
			if state.Active {
				ids[state.Spec.InstrumentID], utcIDs[state.Spec.InstrumentID] = true, true
			}
		}
		if err == nil {
			err = store.EnablePermanentDependencyOmission(from, ids, utcIDs, pipeline.HistoricalSourceTimeframe,
				pipeline.ReconstructClosedIntraday, pipeline.HistoricalBarsEquivalent)
		}
		if err != nil {
			log.Printf("permanent dependency omission held: %v", err)
		}
	}
	if err := configureLiveAdmission(store, storageRoot); err != nil {
		log.Fatalf("independent live history admission held: %v", err)
	}
	volumeLedger := volumeledger.New(storageRoot)
	broker := stream.NewBroker(1024, 128)
	// Reclaim idle replay capacity outside the candle hot path. Every active
	// or recently published stream keeps its full replay/resume window.
	go broker.RunMaintenance(ctx, 5*time.Minute, 45*time.Minute)
	feedTracker := feedstatus.New()
	feedTracker.SetFlowSource("market_session", func() any {
		now := time.Now().In(time.FixedZone("IST", 19800))
		day := now.Format("2006-01-02")
		definition := marketcalendar.EffectiveDefinition(marketcalendar.NSEDerivatives2026())
		phase := marketcalendar.CashClosingPhase(now)
		if _, holiday := definition.ClosedDates[day]; holiday || now.Weekday() == time.Saturday || now.Weekday() == time.Sunday {
			phase = "CLOSED"
		}
		if day >= definition.SupportedTo || day < definition.SupportedFrom {
			phase = "CALENDAR_UNVERIFIED"
		}
		calendarIDs := make([]string, 0, len(directStates))
		for _, state := range directStates {
			if state.Active {
				calendarIDs = append(calendarIDs, state.Binding.Instrument.CalendarID)
			}
		}
		return map[string]any{
			"date_ist":           day,
			"cash_phase":         phase,
			"cash_close":         "15:30",
			"derivative_close":   fmt.Sprintf("15:%02d", marketcalendar.EquityDerivativeCloseMinute(now)),
			"index_expiry_close": fmt.Sprintf("15:%02d", marketcalendar.IndexExpiryCloseMinute(now)),
			"calendar_version":   definition.Version,
			"policy_version":     marketcalendar.PolicyVersion(),
			"certified_until":    definition.SupportedTo,
			"calendar_expiry":    calendarExpiryWarnings(now, calendars, calendarIDs...),
		}
	})

	// Explicit NSE one-minute symbols use historical polling rather than
	// joining index options/futures subscriptions. Disabled by default.
	var nseMinuteSync *upstox.NSEMinuteSync
	var minuteSymbols []marketconfig.NSEMinuteSymbol
	if config != nil {
		minuteSymbols = config.ActiveMinuteSymbols(os.Getenv("QNEXT_NSE_1M_SYNC"))
	}
	if len(minuteSymbols) > 0 {
		nseMinuteSync = &upstox.NSEMinuteSync{
			Client:  upstox.HistoricalRangeClient{Intraday: upstox.IntradayClient{}, MarketTimezone: "Asia/Kolkata"},
			History: store, Resync: broker,
			AccessToken: accessToken,
			Symbols:     minuteSymbols,
			Interval:    5 * time.Minute,
		}
		log.Printf("NSE/BSE 1m historical watchlist enabled: %d instruments, 5m refresh, no live equity WS subscriptions", len(minuteSymbols))
	}

	var historicalRepairer *upstox.HistoricalRepairer
	if config != nil {
		historicalRepairer = &upstox.HistoricalRepairer{
			Client: upstox.HistoricalRangeClient{
				Intraday:       upstox.IntradayClient{},
				MarketTimezone: "Asia/Kolkata",
			},
			AccessToken: accessToken,
			History:     store,
			Ledger:      volumeLedger,
			Calendars:   calendars,
			Markets:     config.EffectiveMarkets(),
			Timeframes:  append([]string(nil), config.Timeframes...),
			Resync:      broker,
		}
	}

	chartTimeframes := marketconfig.DefaultChartTimeframes()
	if config != nil {
		chartTimeframes = config.EffectiveChartTimeframes()
	}

	volumeAliases := make(map[string]string)
	volumeMarkets := marketconfig.DefaultMarkets()
	if config != nil {
		volumeMarkets = config.EffectiveMarkets()
	}
	niftyVolumeSource := "NSE:NIFTY50"
	synVolumeAliases := make(map[string]string, len(volumeMarkets))
	for _, market := range volumeMarkets {
		volumeAliases[market.Synthetic.InstrumentID] = market.Underlying.InstrumentID
		synVolumeAliases[market.Synthetic.InstrumentID] = market.Underlying.InstrumentID
		if strings.EqualFold(strings.TrimSpace(market.Symbol), "NIFTY") {
			niftyVolumeSource = market.Underlying.InstrumentID
		}
	}
	broker.ConfigureSyntheticVolume(synVolumeAliases)
	synPlusID := strings.TrimSpace(os.Getenv("QNEXT_SYN_PLUS_INSTRUMENT_ID"))
	if synPlusID == "" {
		synPlusID = "QNEXT:NIFTY-SYN+"
	}
	volumeAliases[synPlusID] = niftyVolumeSource
	// All enabled markets use their own futures proxy when a SYN+ shadow
	// collector is activated. Never associate another index with NIFTY volume.
	for _, market := range volumeMarkets {
		if strings.EqualFold(strings.TrimSpace(market.Symbol), "NIFTY") {
			continue
		}
		volumeAliases["QNEXT:"+strings.ToUpper(strings.TrimSpace(market.Symbol))+"-SYN+"] = market.Underlying.InstrumentID
	}

	// Opt-in, staging-first. No additional provider subscriptions and no
	// mutation of the candle/volume pipeline. The monitor only inspects bars
	// already published to the existing WSS broker.
	var liveMonitor *liveaudit.Monitor
	if config != nil && strings.TrimSpace(os.Getenv("QNEXT_LIVE_INTEGRITY_MONITOR")) == "1" {
		var continuousIDs []string
		for _, state := range directStates {
			if state.Active {
				continuousIDs = append(continuousIDs, state.Spec.InstrumentID)
			}
		}
		liveMonitor = liveaudit.New(storageRoot, volumeAliases, continuousIDs...)
		liveMonitor.SetDiagnostics(func() (bool, uint64, uint64, uint64) {
			stats, ok := observability.CaptureStats().(capture.FrameStoreStats)
			if !ok {
				return false, 0, 0, broker.AuditDrops()
			}
			return true, stats.Dropped, stats.Errors, broker.AuditDrops()
		})
		broker.SetAuditSink(liveMonitor.Events(), liveMonitor.Targets())
		go liveMonitor.Run(ctx)
		log.Printf("QNext read-only live integrity monitor enabled (raw capture requires QNEXT_RAW_CAPTURE=1)")
	}

	// Feed targets are independent of the chart catalog. A requested feed
	// must pass discovery and its own session-aware freshness gate.
	feedTargets := make([]independentFeedTarget, 0, len(directStates))
	for i, state := range directStates {
		requested := state.Spec.Enabled || (i == 0 && okxConfigError != "") || (i == 1 && swapConfigError != "")
		feedTargets = append(feedTargets, independentFeedTarget{
			ID: state.Spec.InstrumentID, CalendarID: state.Binding.Instrument.CalendarID,
			Requested: requested, Active: state.Active,
		})
	}
	if config != nil {
		for _, market := range config.EffectiveMarkets() {
			feedTargets = append(feedTargets, independentFeedTarget{
				ID: market.Underlying.InstrumentID, CalendarID: market.CalendarID,
				Requested: true, Active: true,
			})
		}
	}

	var capturedFlow orderflow.Recent
	volumeLedger.SetObserver(capturedFlow.ObserveProxy)
	streamHandler := stream.NewWebSocketHandler(broker).(*stream.WebSocketHandler)
	streamTimeframes := make(map[string]bool, len(chartTimeframes))
	for _, timeframe := range chartTimeframes {
		streamTimeframes[timeframe] = true
	}
	streamHandler.AllowSubscription = func(id, timeframe string) bool {
		instrument, ok := registry.Instrument(id)
		return ok && instrument.Visible && instrument.ID == id && streamTimeframes[timeframe]
	}
	go streamHandler.RunCloseClock(ctx)
	// Keep persistence opt-in until staging certifies durable canonical
	// source parity. Retain the read cutover on rollback to fill mixed days.
	var directDerivedFrom, directCanonicalFrom time.Time
	if value := strings.TrimSpace(os.Getenv("QNEXT_DIRECT_CANONICAL_FROM_UTC")); value != "" {
		parsed, parseErr := time.Parse("2006-01-02", value)
		if parseErr == nil && os.Getenv("QNEXT_DERIVED_HISTORY_READS") != "0" {
			directDerivedFrom = parsed
			if os.Getenv("QNEXT_DIRECT_CANONICAL_ONLY") == "1" {
				directCanonicalFrom = parsed
			}
		} else {
			log.Printf("direct canonical persistence remains off: invalid cutover or disabled derived reader")
		}
	}
	var indianDerivedFrom time.Time
	indianOmissionRequested := os.Getenv("QNEXT_INDIAN_VERIFIED_OMISSION") == "1"
	if dependencyRequested {
		// A requested proof cutover must never fall back to the legacy
		// pre-storage suppression path if its prerequisites are missing.
		directCanonicalFrom = time.Time{}
	} else if indianOmissionRequested {
		log.Printf("legacy Indian omission held; use the permanent dependency certification gate")
	}
	var derivedHistory httpapi.HistoryReader
	if os.Getenv("QNEXT_DERIVED_HISTORY_READS") != "0" {
		utcIDs := make(map[string]bool)
		readOnlyUTC := make(map[string]bool)
		for _, state := range directStates {
			// Only the established OKX lane has the derived-read contract.
			if state.Active && state.Binding.Provider == okx.ProviderName {
				utcIDs[state.Spec.InstrumentID] = true
			} else if state.Active {
				// Prepare already certifies the continuous UTC engine contract.
				readOnlyUTC[state.Spec.InstrumentID] = true
			}
		}
		reader := history.NewDerivedReaderWithUTCInstruments(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, utcIDs)
		reader.RegisterUTCReadOnlyInstruments(readOnlyUTC)
		if os.Getenv("QNEXT_CALENDAR_DERIVED_READS") != "0" {
			calendarIDs := make(map[string]string)
			for _, instrument := range registry.ListVisible() {
				if !instrument.Synthetic && instrument.CalendarID != "" {
					calendarIDs[instrument.ID] = instrument.CalendarID
				}
			}
			reader.RegisterCalendarInstruments(calendars, calendarIDs)
		}
		if nseMinuteSync != nil {
			minuteIDs := make(map[string]bool, len(nseMinuteSync.Symbols))
			for _, entry := range nseMinuteSync.Symbols {
				minuteIDs[entry.InstrumentID()] = true
			}
			reader.RegisterMinuteOnlyInstruments(minuteIDs)
		}
		if !directDerivedFrom.IsZero() {
			if err := reader.EnableUTCPartialTargetsFrom(directDerivedFrom); err != nil {
				log.Printf("direct canonical read cutover unavailable: %v", err)
				directCanonicalFrom = time.Time{}
			}
		}
		if value := strings.TrimSpace(os.Getenv("QNEXT_INDIAN_DERIVED_READS_FROM_UTC")); value != "" && config != nil {
			ids := make(map[string]bool)
			for _, market := range config.EffectiveMarkets() {
				ids[market.Underlying.InstrumentID] = true
				ids[market.Synthetic.InstrumentID] = true
				if strings.EqualFold(market.Symbol, "NIFTY") {
					ids["QNEXT:NIFTY-SYN+"] = true
				}
			}
			parsed, parseErr := time.Parse("2006-01-02", value)
			if parseErr == nil {
				parseErr = reader.EnableIndianPartialTargetsFrom(parsed, ids)
			}
			if parseErr != nil {
				log.Printf("Indian canonical read preview unavailable: %v", parseErr)
			} else {
				indianDerivedFrom = parsed
			}
		}
		derivedHistory = reader
	}
	handler := httpapi.New(store, httpapi.Options{
		DerivedHistory:   derivedHistory,
		DirectCatalog:    managedDirectCatalog(directCatalog.List),
		InstrumentSearch: instrumentSearch.Search,
		OrderFlow:        &capturedFlow,
		Version:          version,
		Commit:           commit,
		StartedAt:        started,
		Readiness: func() (bool, []string) {
			persistOK, persistReasons := store.PersistenceReadiness()
			now := time.Now().UTC()
			reasons := evaluateConfiguredReadiness(
				now, started, config != nil, ctx.Err() != nil,
				calendars, feedTracker.MostRecentProcessedMS(upstox.ProviderName, dhan.ProviderName),
				persistOK, persistReasons, feedTargets, feedTracker.InstrumentProcessedMS,
			)
			if directConfigError != "" {
				reasons = append(reasons, "direct_feed_config_invalid")
			}
			return len(reasons) == 0, reasons
		},
		StreamHandler:   streamHandler,
		ChartTimeframes: chartTimeframes,
		LiveBars:        broker,
		VolumeAliases:   volumeAliases,
		Symbols:         registry,
		Calendars:       calendars,
		ResilienceStatus: func() any {
			return resilienceMetrics.Snapshot()
		},
		HistoricalRepairWithOptions: func(
			ctx context.Context,
			days int,
			markets []string,
			reason string,
			intradayOnly bool,
		) (any, error) {
			if historicalRepairer == nil {
				return nil, errors.New("historical repair is unavailable without live market configuration")
			}
			return historicalRepairer.Repair(ctx, upstox.HistoricalRepairRequest{
				Days:         days,
				Markets:      markets,
				Reason:       reason,
				IntradayOnly: intradayOnly,
			})
		},
		HistoricalRepairStatus: func() any {
			if historicalRepairer == nil {
				return upstox.HistoricalRepairStatus{}
			}
			return historicalRepairer.Status()
		},
		FeedStatus: func() any {
			snapshot := feedTracker.Snapshot()
			var integrityStatus any = map[string]any{"enabled": false}
			if liveMonitor != nil {
				integrityStatus = liveMonitor.Snapshot()
			}
			markets := marketconfig.DefaultMarkets()
			if config != nil {
				markets = config.EffectiveMarkets()
			}

			niftyID := "NSE:NIFTY50"
			syntheticID := "QNEXT:NIFTY-SYN"
			marketStatus := make([]map[string]any, 0, len(markets))
			for _, market := range markets {
				marketStatus = append(marketStatus, map[string]any{
					"symbol":                   market.Symbol,
					"underlying_instrument_id": market.Underlying.InstrumentID,
					"synthetic_instrument_id":  market.Synthetic.InstrumentID,
					"exchange":                 market.Exchange,
				})
				// Publish explicit configured identity, even before first tick.
				plusID := market.Synthetic.InstrumentID + "+"
				if instrument, ok := registry.Instrument(plusID); ok && instrument.Visible {
					marketStatus[len(marketStatus)-1]["syn_plus_instrument_id"] = plusID
				} else {
					marketStatus[len(marketStatus)-1]["syn_plus_instrument_id"] = ""
				}
				if strings.EqualFold(market.Symbol, "NIFTY") {
					niftyID = market.Underlying.InstrumentID
					syntheticID = market.Synthetic.InstrumentID
				}
			}

			return map[string]any{
				"live_configured":         config != nil,
				"resilience_configured":   resilienceConfig != nil,
				"nifty_instrument_id":     niftyID,
				"synthetic_instrument_id": syntheticID,
				"markets":                 marketStatus,
				"option_recording":        optionRecording,
				"raw_capture_configured":  config != nil && strings.TrimSpace(os.Getenv("QNEXT_RAW_CAPTURE")) == "1",
				"telemetry":               snapshot,
				"resilience":              resilienceMetrics.Snapshot(),
				"gap_recovery":            gapRecoveryTracker.Snapshot(),
				"raw_retention":           rawRetention.Snapshot(),
				"order_flow":              capturedFlow.Stats(),
				"live_integrity":          integrityStatus,
				"nse_1m":                  nseMinuteStatus(nseMinuteSync),
				"storage_runtime": map[string]any{
					"permanent_history_active": store.PermanentHistoryActive(),
					"dependency_requested":     dependencyRequested,
					"dependency_active":        store.VerifiedCanonicalOmissionStats().DurableDependencies,
					"omitted_records":          store.VerifiedCanonicalOmissionStats().Omitted,
					"held_records":             store.VerifiedCanonicalOmissionStats().Held,
					"independent_requested":    os.Getenv("QNEXT_LIVE_ADMISSION_ROOT") != "",
					"independent_active":       store.IndependentAdmissionActive(),
				},
				"canonical_migration_audit":    map[string]any{"writes": store.CanonicalWriteAudit(), "indian_read_preview_from_utc": indianDerivedFrom, "indian_write_cutover": store.VerifiedCanonicalOmissionStats().Enabled, "indian_write_omission_requested": indianOmissionRequested, "verified_omission": store.VerifiedCanonicalOmissionStats()},
				"direct_canonical_persistence": map[string]any{"enabled": !directCanonicalFrom.IsZero(), "cutover_utc": directCanonicalFrom, "read_cutover_utc": directDerivedFrom},
				"direct_feeds":                 map[string]any{"feeds": directStates, "config_error": directConfigError, "config_source": directSource, "config_path_id": directPathID},
				"okx_xauusd":                   map[string]any{"available": true, "requested": okxRequested, "record_1s": okxRecord1s, "enabled": directStates[0].Active, "config_error": okxConfigError, "instrument_id": okx.InstrumentID, "mode": "trades-all plus 1m and 1s REST repair"},
				"okx_xauusdt":                  map[string]any{"available": true, "requested": swapRequested, "record_1s": swapRecord1s, "enabled": directStates[1].Active, "config_error": swapConfigError, "instrument_id": okx.SwapInstrumentID, "mode": "trades-all plus 1m and 1s REST repair"},
			}
		},
	})

	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		log.Printf("qnext-market-core listening on %s", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	if err := runDirectFeeds(ctx, directStates, store, broker, func(tick domain.Tick) {
		feedTracker.Observe(tick)
		capturedFlow.Observe(tick)
	}, directCanonicalFrom); err != nil {
		log.Printf("direct feed pipeline unavailable: %v", err)
	}
	if nseMinuteSync != nil {
		go func() {
			// Stagger the historical stock refresh from the existing index
			// startup repair to reduce burst requests to the provider.
			timer := time.NewTimer(12 * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			nseMinuteSync.Run(ctx)
		}()
	}
	if historicalRepairer != nil {
		if os.Getenv("QNEXT_DAILY_HISTORY_REPAIR") != "0" {
			go historicalRepairer.RunDailyRepair(ctx, func(err error) {
				log.Printf("scheduled historical repair: %v", err)
			})
		}
		go func() {
			timer := time.NewTimer(3 * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			_, err := historicalRepairer.Repair(ctx, upstox.HistoricalRepairRequest{
				Days:   3,
				Reason: "startup_reconciliation",
			})
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("startup historical repair: %v", err)
			}
		}()
	}

	if config != nil {
		go func() {
			if err := runMarket(
				ctx,
				*config,
				accessToken,
				registry,
				store,
				volumeLedger,
				broker,
				resilienceConfig,
				dhanClientID,
				dhanAccessToken,
				resilienceMetrics,
				feedTracker,
				gapRecoveryTracker,
				streamHandler,
			); err != nil && ctx.Err() == nil {
				errCh <- err
			}
		}()
	} else {
		log.Printf("QNEXT_MARKET_CONFIG is not set; workspace catalog and HTTP/history/stream services are running without live provider ingestion")
	}

	var replayRestart bool
	select {
	case <-ctx.Done():
	case err := <-errCh:
		log.Printf("qnext-market-core fatal runtime error: %v", err)
		replayRestart = errors.Is(err, research.ErrTickFlowRestartRequired)
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP shutdown error: %v", err)
	}
	if err := closeHistoryWritersUntilDrained(10*time.Second, history.CloseAsyncWriters); err != nil {
		log.Printf("history shutdown flush error: %v", err)
	}
	if replayRestart {
		// systemd Restart=on-failure starts a fresh canonical replay.
		os.Exit(1)
	}
}

// closeHistoryWritersUntilDrained does not let a graceful process exit discard
// finalized bars that were accepted into the in-memory writer queue. If the
// bounded shutdown interval expires, the writer has already stopped admission;
// keep the process alive until its accepted queue becomes durable.
func closeHistoryWritersUntilDrained(timeout time.Duration, closeWriters func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	err := closeWriters(ctx)
	cancel()
	if err == nil {
		return nil
	}
	log.Printf("CRITICAL: history drain exceeded %s; waiting for accepted writes to become durable before exit: %v", timeout, err)
	return closeWriters(context.Background())
}

func nseMinuteStatus(syncer *upstox.NSEMinuteSync) any {
	if syncer == nil {
		return map[string]any{"enabled": false, "mode": "historical_polling_not_live_ticks", "timeframe": "1m"}
	}
	return syncer.Snapshot()
}

func buildRegistry(config *marketconfig.Config) (*symbol.Registry, error) {
	registry := symbol.NewRegistry()
	markets := marketconfig.DefaultMarkets()
	if config != nil {
		markets = config.EffectiveMarkets()
	}

	for _, market := range markets {
		if err := registry.Register(symbol.Instrument{
			ID:         market.Underlying.InstrumentID,
			Symbol:     market.Symbol,
			Name:       market.Name,
			AssetClass: "INDEX",
			Exchange:   market.Exchange,
			Currency:   "INR",
			Timezone:   "Asia/Kolkata",
			CalendarID: market.CalendarID,
			Aliases:    market.Aliases,
			Visible:    true,
		}); err != nil {
			return nil, err
		}

		if err := registry.Register(symbol.Instrument{
			ID:         market.Synthetic.InstrumentID,
			Symbol:     market.Symbol + "-SYN",
			Name:       "QNext " + market.Name + " Synthetic",
			AssetClass: "INDEX",
			Exchange:   "QNEXT",
			Currency:   "INR",
			Timezone:   "Asia/Kolkata",
			CalendarID: derivativeCalendarID(market.Exchange, market.CalendarID),
			Aliases:    []string{market.Symbol + " SYN", "SYNTHETIC " + market.Symbol},
			Synthetic:  true,
			Visible:    true,
		}); err != nil {
			return nil, err
		}

		if err := registry.RegisterProvider(symbol.ProviderInstrument{
			Provider:     upstox.ProviderName,
			InstrumentID: market.Underlying.InstrumentID,
			ProviderKey:  market.Underlying.ProviderKey,
		}); err != nil {
			return nil, err
		}

		for _, leg := range market.Synthetic.Legs {
			if err := registry.Register(symbol.Instrument{
				ID:         leg.InstrumentID,
				Symbol:     leg.InstrumentID,
				Name:       leg.InstrumentID,
				AssetClass: "OPTION",
				Exchange:   market.Exchange,
				Currency:   "INR",
				Timezone:   "Asia/Kolkata",
				CalendarID: derivativeCalendarID(market.Exchange, market.CalendarID),
				Visible:    false,
			}); err != nil {
				return nil, err
			}
			if err := registry.RegisterProvider(symbol.ProviderInstrument{
				Provider:     upstox.ProviderName,
				InstrumentID: leg.InstrumentID,
				ProviderKey:  leg.ProviderKey,
			}); err != nil {
				return nil, err
			}
		}
	}

	// Historical NSE 1m symbols appear in QNext's normal symbol search, but
	// do not enter the synthetic assembler, futures proxy, or Upstox live
	// WebSocket subscription demand. Their minute bars are restored separately.
	if config != nil {
		for _, entry := range config.ActiveMinuteSymbols(os.Getenv("QNEXT_NSE_1M_SYNC")) {
			assetClass := "EQUITY"
			if entry.IsIndex() {
				assetClass = "INDEX"
			}
			if err := registry.Register(symbol.Instrument{
				ID:         entry.InstrumentID(),
				Symbol:     strings.ToUpper(strings.TrimSpace(entry.Symbol)),
				Name:       entry.Name,
				AssetClass: assetClass,
				DataMode:   "historical_1m",
				Exchange:   entry.Exchange(), Currency: "INR", Timezone: "Asia/Kolkata",
				CalendarID: entry.Exchange() + "_EQ", Visible: true,
			}); err != nil {
				return nil, err
			}
			if err := registry.RegisterProvider(symbol.ProviderInstrument{
				Provider:     upstox.ProviderName,
				InstrumentID: entry.InstrumentID(), ProviderKey: entry.ProviderKey,
			}); err != nil {
				return nil, err
			}
		}
	}
	return registry, nil
}

func runMarket(
	ctx context.Context,
	config marketconfig.Config,
	accessToken string,
	registry *symbol.Registry,
	store *history.Store,
	volumeLedger *volumeledger.Ledger,
	broker *stream.Broker,
	resilienceConfig *resilience.Config,
	dhanClientID string,
	dhanAccessToken string,
	resilienceMetrics *resilience.Metrics,
	feedTracker *feedstatus.Tracker,
	gapRecoveryTracker *upstox.GapRecoveryTracker,
	shadowHandlers ...*stream.WebSocketHandler,
) (runErr error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer func() {
		if cause := context.Cause(ctx); errors.Is(cause, research.ErrTickFlowRestartRequired) {
			runErr = cause
		}
	}()
	engine := candle.New("candle-v2-session-aligned")
	var canonicalPipeline *pipeline.Pipeline
	var err error
	if selection := config.OneSecondSelection(); selection != nil {
		canonicalPipeline, err = pipeline.NewWithOneSecondSelection(engine, store, config.Timeframes, selection)
	} else {
		canonicalPipeline, err = pipeline.New(engine, store, config.Timeframes)
	}
	if err != nil {
		return err
	}

	// All shared pipeline writers now use canonical 5s for 10s/45s.
	// Physical write omission remains separately proof-gated.

	subscriptions, err := upstox.NewSubscriptionState(
		"qnext-market-core",
		upstox.ModeLTPC,
		config.ProviderKeys(),
	)
	if err != nil {
		return err
	}

	var syntheticSequence atomic.Uint64
	nextSyntheticSequence := func() uint64 {
		return syntheticSequence.Add(1)
	}

	markets := config.EffectiveMarkets()
	syntheticEngines := make([]qruntime.SyntheticAssembler, 0, len(markets))
	directInstruments := make(map[string]bool, len(markets))

	for index, market := range markets {
		directInstruments[market.Underlying.InstrumentID] = true
		syntheticConfig := market.Synthetic

		if syntheticConfig.Auto != nil {
			auto := syntheticConfig.Auto
			manager, managerErr := autolegs.New(autolegs.Config{
				UnderlyingInstrumentID: market.Underlying.InstrumentID,
				SyntheticInstrumentID:  syntheticConfig.InstrumentID,
				Version:                syntheticConfig.Version,
				StrikeInterval:         auto.StrikeInterval,
				ActiveStrikes:          auto.ActiveStrikes,
				WarmStrikes:            auto.WarmStrikes,
				HysteresisPoints:       auto.ATMHysteresisPoints,
				Confirmation:           time.Duration(auto.ATMConfirmationMS) * time.Millisecond,
				MinimumValidCandidates: syntheticConfig.MinimumValidCandidates,
				MaxLegAge:              time.Duration(syntheticConfig.MaxLegAgeMS) * time.Millisecond,
				MaxLegTimeSkew:         time.Duration(syntheticConfig.MaxLegTimeSkewMS) * time.Millisecond,
			}, upstox.OptionLegResolver{
				Client:        upstox.OptionContractsClient{},
				AccessToken:   accessToken,
				UnderlyingKey: market.Underlying.ProviderKey,
				Registry:      registry,
			}, subscriptions, nextSyntheticSequence, func(err error) {
				log.Printf("%s auto-leg manager: %v", syntheticConfig.InstrumentID, err)
			})
			if managerErr != nil {
				return managerErr
			}
			syntheticEngines = append(syntheticEngines, manager)

			if feedTracker != nil {
				managerRef := manager
				feedTracker.SetSyntheticStatusFor(
					syntheticConfig.InstrumentID,
					func() any { return managerRef.Status() },
				)
				if index == 0 || strings.EqualFold(market.Symbol, "NIFTY") {
					feedTracker.SetSyntheticStatus(func() any { return managerRef.Status() })
				}
			}

			managerRef := manager
			syntheticID := syntheticConfig.InstrumentID
			go func() {
				if runErr := managerRef.Run(ctx); runErr != nil && ctx.Err() == nil {
					log.Printf("%s auto-leg manager stopped: %v", syntheticID, runErr)
				}
			}()
			continue
		}

		legs := make([]synthetic.LegBinding, 0, len(syntheticConfig.Legs))
		for _, leg := range syntheticConfig.Legs {
			side := synthetic.LegCall
			if strings.EqualFold(leg.Side, "PUT") {
				side = synthetic.LegPut
			}
			legs = append(legs, synthetic.LegBinding{
				InstrumentID: leg.InstrumentID,
				Strike:       leg.Strike,
				Side:         side,
			})
		}
		assembler, assemblerErr := synthetic.NewAssembler(synthetic.Definition{
			ID:                     syntheticConfig.InstrumentID,
			Version:                syntheticConfig.Version,
			MinimumValidCandidates: syntheticConfig.MinimumValidCandidates,
			MaxLegAge:              time.Duration(syntheticConfig.MaxLegAgeMS) * time.Millisecond,
			MaxLegTimeSkew:         time.Duration(syntheticConfig.MaxLegTimeSkewMS) * time.Millisecond,
		}, legs, nextSyntheticSequence)
		if assemblerErr != nil {
			return assemblerErr
		}
		syntheticEngines = append(syntheticEngines, assembler)
	}

	proxyMarkets := make([]volumeproxy.Market, 0, len(markets))
	for _, market := range markets {
		proxyMarkets = append(proxyMarkets, volumeproxy.Market{
			Symbol:             market.Symbol,
			Exchange:           market.Exchange,
			CalendarID:         market.CalendarID,
			TargetInstrumentID: market.Underlying.InstrumentID,
		})
	}

	var volumeRouter qruntime.VolumeProxyRouter
	proxyManager, proxyErr := volumeproxy.New(
		upstox.FutureContractsClient{},
		accessToken,
		registry,
		subscriptions,
		proxyMarkets,
	)
	if proxyErr != nil {
		log.Printf("index futures volume proxy unavailable: %v", proxyErr)
	} else {
		proxyManager.AutoRenew = strings.TrimSpace(os.Getenv("QNEXT_FUTURES_AUTO_RENEW")) == "1"
		if proxyManager.AutoRenew {
			log.Printf("QNext enabled-futures auto-renew armed (staging opt-in, capped at two attempts per session)")
		}
		volumeRouter = proxyManager
		feedTracker.SetVolumeStatus(proxyManager.Status)
		go func() {
			if refreshErr := proxyManager.Refresh(ctx, time.Now().UTC()); refreshErr != nil &&
				ctx.Err() == nil {
				log.Printf("index futures volume proxy refresh: %v", refreshErr)
			}
			proxyManager.Run(ctx)
		}()
	}

	marketSink := &qruntime.MarketSink{
		Pipeline:          canonicalPipeline,
		SyntheticRouter:   qruntime.NewSyntheticRouter(syntheticEngines),
		Publisher:         broker,
		DirectInstruments: directInstruments,
		VolumeProxy:       volumeRouter,
		VolumeRecorder:    volumeLedger,
		Observer:          feedTracker.Observe,
	}
	dedupe := integrity.NewDedupeSink(8192, marketSink.Handle)

	normalizer, err := upstox.NewNormalizer(registry)
	if err != nil {
		return err
	}
	var providerSequence atomic.Uint64
	wire := &upstox.WireClient{
		Authorizer:          upstox.Authorizer{},
		Dialer:              upstox.GorillaDialer{},
		Decoder:             upstox.ProtobufDecoder{},
		Normalizer:          normalizer,
		SubscriptionUpdates: subscriptions.Updates(),
		NextSequence: func() uint64 {
			return providerSequence.Add(1)
		},
		InactivityTimeout: 20 * time.Second,
		WatchdogInterval:  5 * time.Second,
		WatchdogActive:    regularMarketSessionActive,
		Health:            &upstox.WireHealth{},
	}
	poolPolicy, poolEnabled, err := upstoxPoolPolicy()
	if err != nil {
		return err
	}
	feedTracker.SetFlowSource("upstox", func() any { return wire.Health.Snapshot() })
	if strings.TrimSpace(os.Getenv("QNEXT_SHARED_UPSTOX")) == "1" {
		if len(shadowHandlers) != 1 || shadowHandlers[0] == nil {
			return errors.New("shared Upstox requires the existing stream handler")
		}
		if err := attachSharedResearch(ctx, wire, subscriptions, config, accessToken, shadowHandlers[0], feedTracker, store, poolPolicy, cancel); err != nil {
			return err
		}
	}
	if strings.TrimSpace(os.Getenv("QNEXT_RAW_CAPTURE")) == "1" {
		wire.CaptureFrame = capture.NewFrameStore(env("QNEXT_STORAGE_ROOT", "./storage"), upstox.ProviderName).Append
	}

	recovery := &upstox.IntradayRecovery{
		Client:        upstox.IntradayClient{},
		AccessToken:   accessToken,
		Registry:      registry,
		History:       store,
		Ledger:        volumeLedger,
		Timeframes:    config.RecoverableTimeframes(),
		InstrumentIDs: directInstruments,
		Resync:        broker,
		Status:        gapRecoveryTracker,
	}

	request := subscriptions.Snapshot()
	var runner upstox.StreamRunner = wire
	if poolEnabled {
		pool := &upstox.PoolRunner{
			Wire:   wire,
			Policy: poolPolicy,
			OnRecoveryError: func(err error) {
				log.Printf("Upstox pool gap recovery failed: %v", err)
			},
		}
		feedTracker.SetFlowSource("upstox", func() any { return pool.Snapshot() })
		runner = pool
		if resilienceConfig == nil {
			pool.Recovery = recovery
			return pool.Run(ctx, accessToken, request, dedupe.Handle)
		}
		// Authority-switch recovery remains the sole owner in resilience mode.
	}
	if resilienceConfig == nil {
		supervisor := &upstox.Supervisor{
			Runner:          wire,
			Recovery:        recovery,
			RequestSnapshot: subscriptions.Snapshot,
			OnRecoveryError: func(err error) {
				log.Printf("Upstox gap recovery failed; keeping Market Core online and retrying stream: %v", err)
			},
		}
		return supervisor.Run(ctx, accessToken, request, dedupe.Handle)
	}

	return runResilientMarket(
		ctx,
		config,
		*resilienceConfig,
		accessToken,
		dhanClientID,
		dhanAccessToken,
		registry,
		store,
		runner,
		recovery,
		request,
		subscriptions.Snapshot,
		dedupe.Handle,
		resilienceMetrics,
	)
}

func nonExactRecoveryTimeframes(timeframes []string) []string {
	recoverable := map[string]bool{"1m": true}
	result := make([]string, 0, len(timeframes))
	for _, timeframe := range timeframes {
		if !recoverable[timeframe] {
			result = append(result, timeframe)
		}
	}
	return result
}

// Cash-index and derivative instrument calendars are separate: options and
// parity synthetics continue trading after the underlying index spot closes.
func derivativeCalendarID(exchange, fallback string) string {
	switch strings.ToUpper(strings.TrimSpace(exchange)) {
	case "NSE":
		return "NSE_FO"
	case "BSE":
		return "BSE_FO"
	default:
		return fallback
	}
}

func regularMarketSessionActive(at time.Time) bool {
	definition := marketcalendar.EffectiveDefinition(marketcalendar.NSEDerivatives2026())
	location, err := time.LoadLocation(definition.Timezone)
	if err != nil {
		return false
	}
	local := at.In(location)
	day := local.Format("2006-01-02")
	if day < definition.SupportedFrom || day >= definition.SupportedTo {
		return false
	}
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false
	}
	if _, closed := definition.ClosedDates[local.Format("2006-01-02")]; closed {
		return false
	}

	open := time.Date(
		local.Year(), local.Month(), local.Day(),
		definition.RegularOpen.Hour, definition.RegularOpen.Minute,
		0, 0, location,
	)
	closeAt := time.Date(
		local.Year(), local.Month(), local.Day(),
		definition.RegularClose.Hour, marketcalendar.EquityDerivativeCloseMinute(at),
		0, 0, location,
	)
	return !local.Before(open) && local.Before(closeAt)
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
