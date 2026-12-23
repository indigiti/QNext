package main

import (
	"context"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/feedstatus"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/marketconfig"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
	"github.com/indigiti/QNext/services/market-core/internal/research"
	"github.com/indigiti/QNext/services/market-core/internal/stream"
)

// attachSharedResearch owns SYN+ in shared transport mode. The standalone
// collector is retained for legacy transport and maintenance commands. The
// existing price, history and live volume reconciliation contracts are reused.
func attachSharedResearch(ctx context.Context, wire *upstox.WireClient, subscriptions *upstox.SubscriptionState, config marketconfig.Config, token string, handler *stream.WebSocketHandler, tracker *feedstatus.Tracker, chartStore *history.Store, poolPolicy upstox.PoolPolicy, requestReplayRestart func(error)) error {
	target := strings.ToUpper(strings.TrimSpace(env("QNEXT_DATA_COLLECTOR_MARKET", "NIFTY")))
	var market marketconfig.MarketConfig
	found := false
	for _, candidate := range config.EffectiveMarkets() {
		if strings.EqualFold(candidate.Symbol, target) {
			market = candidate
			found = true
			break
		}
	}
	if !found {
		return errors.New("shared research market is not configured")
	}
	wing := sharedResearchInt("QNEXT_DATA_COLLECTOR_WING_STRIKES", 20)
	fullWing := sharedResearchInt("QNEXT_DATA_COLLECTOR_FULL_WING_STRIKES", 5)
	if wing == 0 {
		wing = 20
	}
	if fullWing == 0 {
		fullWing = 5
	}
	if fullWing > wing {
		return errors.New("shared research strike wings are invalid")
	}

	var compactJournalFrom time.Time
	if value := strings.TrimSpace(os.Getenv("QNEXT_SYN_PLUS_COMPACT_JOURNAL_FROM_UTC")); value != "" {
		parsed, err := time.Parse("2006-01-02", value)
		if err != nil {
			return errors.New("invalid compact SYN+ journal UTC date")
		}
		compactJournalFrom = parsed
	}
	root := env("QNEXT_STORAGE_ROOT", "./storage")
	canonicalMode, parallelWrites, err := sharedResearchModes(os.Getenv("QNEXT_SYN_PLUS_CANONICAL_PIPELINE"), os.Getenv("QNEXT_RESEARCH_PARALLEL_WRITES"))
	if err != nil {
		return err
	}
	store, err := research.NewJSONLStore(root)
	if err != nil {
		return err
	}
	var options *research.OptionsCollector
	optionalRecording := len(research.OptionSnapshotIntervals()) != 0
	if !optionalRecording {
		// Chart-only mode needs no optional writer or duplicate consumer.
	} else if parallelWrites {
		// Separate files and locks: option snapshots and SYN+ snapshots
		// retain their own durable append guarantees.
		options, err = research.NewOptionsCollector(root)
	} else {
		options, err = research.NewOptionsCollectorWithStore(store)
	}
	if err != nil {
		_ = store.Close()
		return err
	}
	instrumentID := env("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:"+market.Symbol+"-SYN+")
	chartTimeframes := config.RecordingTimeframes(instrumentID, config.Timeframes)
	canonicalEnabled := false
	if canonicalMode != "0" {
		canonicalEnabled, err = handler.ActivateCanonicalSynPlus(root, instrumentID, chartTimeframes, chartStore, time.Now().UTC(), canonicalMode == "1")
		if err != nil {
			if options != nil {
				_ = options.Close()
			}
			_ = store.Close()
			return err
		}
		if canonicalEnabled {
			// The bridge owns formation and history; research stores only
			// snapshots. The prior shadow/history engines cannot double-write.
			chartTimeframes = nil
		} else {
			log.Printf("SYN+ automatic activation blocked by recovery preflight; retaining existing chart path (see synthetic status)")
		}
	}
	var dependencyFrom time.Time
	if stats := chartStore.VerifiedCanonicalOmissionStats(); stats.DurableDependencies {
		dependencyFrom = stats.From
	}
	tickMode, err := sharedResearchTickFlow(os.Getenv("QNEXT_SYN_PLUS_TICK_FLOW"))
	if err != nil {
		if options != nil {
			_ = options.Close()
		}
		_ = store.Close()
		return err
	}
	tickFlow := tickMode != "0" && canonicalEnabled
	if tickMode == "1" && !canonicalEnabled {
		if options != nil {
			_ = options.Close()
		}
		_ = store.Close()
		return errors.New("SYN+ tick flow requires certified canonical recovery")
	}
	if tickMode == "auto" && !canonicalEnabled {
		log.Printf("SYN+ tick flow held: canonical recovery unavailable")
	}
	// Do not append observations older than the recovered journal prefix.
	tickStart := time.Now().UTC()
	tickCount := 0
	var tickBytes int64
	if tickFlow {
		cursor, replayErr := research.ReplaySynPlusDayFrom(root, instrumentID, tickStart, nil, func(research.SynPlusSnapshot) error { return nil })
		if replayErr != nil || (cursor.Bytes > 0 && !cursor.Complete) {
			if options != nil {
				_ = options.Close()
			}
			_ = store.Close()
			return errors.New("SYN+ tick flow requires a complete ordered journal prefix")
		}
		tickCount = cursor.Count
		tickBytes = cursor.Bytes
	}
	var lastLog time.Time
	plus, err := research.NewSynPlusCollectorWithStore(store, research.SynPlusConfig{
		InstrumentID:            instrumentID,
		Version:                 env("QNEXT_SYN_PLUS_VERSION", strings.ToLower(market.Symbol)+"-syn-plus-v1"),
		MinimumValidCandidates:  market.Synthetic.MinimumValidCandidates,
		MaxLegAge:               time.Duration(market.Synthetic.MaxLegAgeMS) * time.Millisecond,
		MaxLegTimeSkew:          time.Duration(market.Synthetic.MaxLegTimeSkewMS) * time.Millisecond,
		ChartTimeframes:         chartTimeframes,
		CompactJournalFrom:      compactJournalFrom,
		PermanentDependencyFrom: dependencyFrom,
		TickFlow:                tickFlow,
		TickFlowStartAfter:      tickStart,
		TickFlowInitialCount:    tickCount,
		TickFlowInitialBytes:    tickBytes,
		OnClockChecked: func(at time.Time) error {
			return handler.AdvanceLocalSynPlusClock(instrumentID, at)
		},
		OnSnapshotChecked: func(snapshot research.SynPlusSnapshot) error {
			if err := handler.ObserveLocalSynPlus(snapshot); err != nil {
				if canonicalEnabled {
					return err
				}
				log.Printf("shared SYN+ live snapshot: %v", err)
			}
			if time.Since(lastLog) >= 15*time.Second {
				lastLog = time.Now()
				log.Printf("shared SYN+ snapshot quality=%s valid=%d rejected=%d", snapshot.Quality, snapshot.ValidCandidates, snapshot.RejectedCandidates)
			}
			return nil
		},
		OnChartError: func(err error) {
			log.Printf("shared SYN+ chart persistence: %v", err)
		},
	})
	if err != nil {
		if options != nil {
			_ = options.Close()
		}
		_ = store.Close()
		return err
	}

	if canonicalEnabled {
		go handler.RunSynPlusPriceCheckpoints(ctx, root, instrumentID, 15*time.Minute)
	}

	var optionalLane *research.OptionalResearchLane
	if options != nil && parallelWrites {
		optionalLane = research.NewOptionalResearchLane(options)
	}
	worker := research.NewSharedResearchSupervisor(func(worker *research.SharedLiveResearch) {
		worker.ValidateDemand = func(demand map[string]upstox.SubscriptionMode) error {
			return upstox.ValidateSharedCapacity(poolPolicy, upstox.SharedSubscriptionDemand{
				Production: subscriptions.ProductionDemand(),
				Research:   demand,
			})
		}
		worker.WatchdogActive = regularMarketSessionActive
		worker.OptionTimeout = 30 * time.Second
		worker.TickFlow = tickFlow
		worker.UnderlyingKey = market.Underlying.ProviderKey
	})
	tracker.SetFlowSource("shared_research", func() any {
		status := worker.Status()
		status["configured_connection_budget"] = poolPolicy.MaxConnections
		status["configured_keys_per_connection"] = poolPolicy.KeysPerConnection
		status["parallel_boundary_writes"] = parallelWrites && optionalRecording
		status["optional_recording_active"] = optionalRecording
		if optionalLane != nil {
			state := optionalLane.Status()
			status["optional_recording_lane"] = state
			status["optional_recording_active"] = state["failed"] != true && state["closed"] != true
		}
		status["canonical_pipeline_requested"] = canonicalMode
		status["canonical_pipeline_active"] = canonicalEnabled
		status["compact_journal_from_utc"] = compactJournalFrom
		status["tick_flow_requested"] = tickMode != "0"
		status["tick_flow_mode"] = tickMode
		status["tick_flow_active"] = tickFlow
		status["tick_flow"] = plus.TickFlowStatus()
		return status
	})
	wire.SharedDemand = func() upstox.SharedSubscriptionDemand {
		return upstox.SharedSubscriptionDemand{Production: subscriptions.ProductionDemand(), Research: worker.Demand()}
	}
	wire.DemandUpdates = worker.Updates()
	wire.OnEnvelope = worker.Offer
	go func() {
		var restartErr error
		// Release the research journal before signalling the process owner.
		defer func() {
			if restartErr != nil && requestReplayRestart != nil {
				requestReplayRestart(restartErr)
			}
		}()
		defer store.Close()
		if optionalLane != nil {
			defer optionalLane.Close()
		} else if options != nil {
			defer options.Close()
		}
		defer plus.Close()
		reset := func() upstox.ResearchSink {
			plus.ResetLiveState()
			if options == nil {
				return research.NewChartResearchStateHub(plus)
			}
			if optionalLane != nil {
				optionalLane.ResetLiveState()
				// Mandatory pricing goes first; optional disk stalls never hold it.
				return research.NewChartResearchStateHub(plus, optionalLane)
			}
			options.ResetLiveState()
			return research.NewChartResearchStateHub(options, plus)
		}
		if err := worker.Run(ctx, upstox.OptionContractsClient{}, token, market.Underlying.ProviderKey, wing, fullWing, reset, func(err error) {
			if optionalLane != nil {
				optionalLane.ResetLiveState()
			}
			log.Printf("shared SYN+ research recovering: %v", err)
		}); err != nil && ctx.Err() == nil {
			log.Printf("shared SYN+ supervisor stopped: %v", err)
			if errors.Is(err, research.ErrTickFlowRestartRequired) {
				restartErr = err
			}
		}
	}()
	log.Printf("shared Upstox transport enabled for %s; SYN+ uses existing market feed", market.Symbol)
	return nil
}

func sharedResearchInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value < 0 {
		return fallback
	}
	return value
}

// Automatic canonical activation is the default for the shared-feed path.
// Explicit 1 requires successful recovery; 0 is the off-session rollback.
func sharedResearchModes(canonical, parallel string) (string, bool, error) {
	canonical = strings.ToLower(strings.TrimSpace(canonical))
	if canonical == "" {
		canonical = "auto"
	}
	if canonical != "auto" && canonical != "0" && canonical != "1" {
		return "", false, errors.New("QNEXT_SYN_PLUS_CANONICAL_PIPELINE must be auto, 0 or 1")
	}
	switch strings.TrimSpace(parallel) {
	case "", "1":
		return canonical, true, nil
	case "0":
		return canonical, false, nil
	default:
		return "", false, errors.New("QNEXT_RESEARCH_PARALLEL_WRITES must be 0 or 1")
	}
}

// Managed startup requests tick flow automatically after canonical recovery.
// Explicit 0 retains the legacy price sampling mode; 1 requires recovery.
func sharedResearchTickFlow(value string) (string, error) {
	switch value = strings.TrimSpace(value); value {
	case "", "auto":
		return "auto", nil
	case "0", "1":
		return value, nil
	default:
		return "", errors.New("QNEXT_SYN_PLUS_TICK_FLOW must be auto, 0 or 1")
	}
}
