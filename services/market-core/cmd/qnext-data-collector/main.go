package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/capture"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/marketconfig"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
	"github.com/indigiti/QNext/services/market-core/internal/research"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--replay-admission" {
		if err := admissionReplayCLI(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--materialize-live-reference" {
		if err := materializeReferenceCLI(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	accessToken := strings.TrimSpace(os.Getenv("UPSTOX_ACCESS_TOKEN"))
	if accessToken == "" {
		log.Fatal("UPSTOX_ACCESS_TOKEN is required")
	}
	if path := strings.TrimSpace(os.Getenv("QNEXT_MARKET_CONFIG")); path != "" {
		policyPath := filepath.Join(filepath.Dir(path), "session-policy.json")
		if err := marketcalendar.LoadOptionalPolicy(policyPath); err != nil {
			log.Fatalf("load market session policy: %v", err)
		}
		go marketcalendar.RunPolicyReload(ctx, policyPath, func(err error) {
			log.Printf("market session policy reload rejected: %v", err)
		})
	}
	market, candleTimeframes, err := configuredMarket()
	if err != nil {
		log.Fatal(err)
	}
	storageRoot := env("QNEXT_STORAGE_ROOT", "./storage")
	if strings.TrimSpace(os.Getenv("QNEXT_SHARED_UPSTOX")) == "1" {
		log.Print("SYN+ diagnostic stage=SHARED_TRANSPORT")
		<-ctx.Done()
		return
	}

	store, err := research.NewJSONLStore(storageRoot)
	if err != nil {
		log.Fatalf("create research storage: %v", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			log.Printf("close research storage: %v", err)
		}
	}()

	var collector *research.OptionsCollector
	if len(research.OptionSnapshotIntervals()) != 0 {
		collector, err = research.NewOptionsCollectorWithStore(store)
		if err != nil {
			log.Fatalf("create research collector: %v", err)
		}
		defer func() {
			if err := collector.Close(); err != nil {
				log.Printf("close research collector: %v", err)
			}
		}()
	}

	shadowPublisher := newSynPlusShadowPublisher(
		env("QNEXT_MARKET_CORE_URL", "http://127.0.0.1:18080"),
		accessToken,
	)
	defer shadowPublisher.Close()

	_, dependencyFrom, dependencyErr := retention.DependencyCutover(storageRoot)
	if dependencyErr != nil {
		log.Printf("SYN+ permanent dependency omission held: %v", dependencyErr)
	}
	var lastSnapshotLog time.Time
	synPlus, err := research.NewSynPlusCollectorWithStore(store, research.SynPlusConfig{
		InstrumentID:            env("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:"+market.Symbol+"-SYN+"),
		Version:                 env("QNEXT_SYN_PLUS_VERSION", strings.ToLower(market.Symbol)+"-syn-plus-v1"),
		MinimumValidCandidates:  market.Synthetic.MinimumValidCandidates,
		MaxLegAge:               time.Duration(market.Synthetic.MaxLegAgeMS) * time.Millisecond,
		MaxLegTimeSkew:          time.Duration(market.Synthetic.MaxLegTimeSkewMS) * time.Millisecond,
		ChartTimeframes:         candleTimeframes,
		PermanentDependencyFrom: dependencyFrom,
		OnSnapshot: func(snapshot research.SynPlusSnapshot) {
			now := time.Now()
			if now.Sub(lastSnapshotLog) >= 15*time.Second {
				lastSnapshotLog = now
				log.Printf("SYN+ diagnostic snapshot quality=%s valid=%d rejected=%d", snapshot.Quality, snapshot.ValidCandidates, snapshot.RejectedCandidates)
			}
			shadowPublisher.Publish(snapshot)
		},
		OnChartError: func(err error) {
			log.Printf("SYN+ chart persistence: %v", err)
		},
	})
	if err != nil {
		log.Fatalf("create SYN+ collector: %v", err)
	}
	defer func() {
		if err := synPlus.Close(); err != nil {
			log.Printf("close SYN+ collector: %v", err)
		}
	}()

	runner := &upstox.ResearchRunner{
		Authorizer:      upstox.Authorizer{},
		Dialer:          upstox.GorillaDialer{},
		Decoder:         upstox.ProtobufDecoder{},
		Contracts:       upstox.OptionContractsClient{},
		GUID:            "qnext-data-collector",
		WingStrikes:     envInt("QNEXT_DATA_COLLECTOR_WING_STRIKES", 20),
		FullWingStrikes: envInt("QNEXT_DATA_COLLECTOR_FULL_WING_STRIKES", 5),
		OnStage: func(stage string) {
			log.Printf("SYN+ diagnostic stage=%s", stage)
		},
		OnError: func(err error) {
			log.Printf("qnext-data-collector reconnecting after error: %v", err)
		},
	}
	if strings.TrimSpace(os.Getenv("QNEXT_DATA_COLLECTOR_RAW_CAPTURE")) == "1" {
		runner.CaptureFrame = capture.NewFrameStore(storageRoot, "upstox-research").Append
	}

	log.Printf(
		"qnext-data-collector starting market=%s underlying=%s wing=%d full_wing=%d syn_plus=%s chart_timeframes=%s",
		market.Symbol,
		market.Underlying.ProviderKey,
		runner.WingStrikes,
		runner.FullWingStrikes,
		env("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:"+market.Symbol+"-SYN+"),
		strings.Join(candleTimeframes, ","),
	)
	hub := research.NewChartResearchStateHub(synPlus)
	if collector != nil {
		hub = research.NewChartResearchStateHub(collector, synPlus)
	}
	if err := runner.Run(ctx, accessToken, market.Underlying.ProviderKey, hub); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("qnext-data-collector stopped: %v", err)
	}
}

func configuredMarket() (marketconfig.MarketConfig, []string, error) {
	timeframes := marketconfig.DefaultEnabledTimeframes()
	var recording marketconfig.Config
	if path := strings.TrimSpace(os.Getenv("QNEXT_MARKET_CONFIG")); path != "" {
		config, err := marketconfig.Load(path)
		if err != nil {
			return marketconfig.MarketConfig{}, nil, err
		}
		recording = config
	} else {
		recording.Timeframes = timeframes
	}
	recording, err := recording.WithStorageRecordingProfile(env("QNEXT_STORAGE_ROOT", "./storage"), os.Getenv("QNEXT_CANONICAL_RECORDING_PROFILE") == "1")
	if err != nil {
		return marketconfig.MarketConfig{}, nil, err
	}
	markets := recording.EffectiveMarkets()
	timeframes = recording.Timeframes
	target := strings.ToUpper(strings.TrimSpace(env("QNEXT_DATA_COLLECTOR_MARKET", "NIFTY")))
	for _, market := range markets {
		if strings.ToUpper(strings.TrimSpace(market.Symbol)) == target {
			id := env("QNEXT_SYN_PLUS_INSTRUMENT_ID", "QNEXT:"+market.Symbol+"-SYN+")
			return market, recording.RecordingTimeframes(id, timeframes), nil
		}
	}
	return marketconfig.MarketConfig{}, nil, errors.New("selected index is not configured for the SYN+ data collector")
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return fallback
	}
	return value
}
