package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
	"github.com/indigiti/QNext/services/market-core/internal/provider/directfeed"
	qruntime "github.com/indigiti/QNext/services/market-core/internal/runtime"
	"github.com/indigiti/QNext/services/market-core/internal/stream"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

type directFeedState struct {
	Spec                         directfeed.Spec    `json:"spec"`
	Active                       bool               `json:"active"`
	Error                        string             `json:"error,omitempty"`
	Provider                     string             `json:"provider,omitempty"`
	Exchange                     string             `json:"exchange,omitempty"`
	HistoryTimeframes            []string           `json:"history_timeframes,omitempty"`
	CanonicalRecordingTimeframes []string           `json:"canonical_recording_timeframes,omitempty"`
	Binding                      directfeed.Binding `json:"-"`
}

func prepareDirectFeeds(ctx context.Context, adapters *directfeed.Registry, symbols *symbol.Registry, calendars *marketcalendar.Registry, specs []directfeed.Spec) []directFeedState {
	states := make([]directFeedState, len(specs))
	// Four bounded discovery workers prevent one unavailable market from
	// consuming the entire startup deadline before other feeds are attempted.
	discoveryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	workers := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, spec := range specs {
		states[i].Spec = spec
		if !spec.Enabled {
			continue
		}
		wg.Add(1)
		go func(i int, spec directfeed.Spec) {
			defer wg.Done()
			select {
			case workers <- struct{}{}:
			case <-discoveryCtx.Done():
				states[i].Error = discoveryCtx.Err().Error()
				return
			}
			defer func() { <-workers }()
			single, stop := context.WithTimeout(discoveryCtx, 10*time.Second)
			defer stop()
			binding, err := adapters.Discover(single, spec, calendars)
			if err != nil {
				states[i].Error = err.Error()
				return
			}
			states[i].Binding = binding
		}(i, spec)
	}
	wg.Wait()
	for i := range states {
		state := &states[i]
		if !state.Spec.Enabled {
			continue
		}
		binding := state.Binding
		if state.Error == "" {
			if err := symbols.RegisterMapped(binding.Instrument, symbol.ProviderInstrument{
				Provider: binding.Provider, InstrumentID: binding.Instrument.ID, ProviderKey: binding.Key,
			}); err != nil {
				state.Error = err.Error()
			}
		}
		if state.Error != "" {
			log.Printf("direct feed %s unavailable: %s", state.Spec.InstrumentID, state.Error)
			state.Binding = directfeed.Binding{}
			continue
		}
		state.Active = true
		state.Provider = binding.Provider
		state.Exchange = binding.Instrument.Exchange
		// Prepared streaming lanes are independent of REST repair support.
		// This is a recording plan, not evidence of received/durable candles.
		state.CanonicalRecordingTimeframes = []string{"5s", "1m"}
		if state.Spec.Record1s {
			state.CanonicalRecordingTimeframes = []string{"1s", "5s", "1m"}
		}
		for _, tf := range []string{"1s", "5s", "1m"} {
			if binding.SupportsHistory(tf) {
				state.HistoryTimeframes = append(state.HistoryTimeframes, tf)
			}
		}
	}
	return states
}

func configuredDirectFeeds(path string, reserved ...string) ([]directfeed.Spec, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	specs, err := directfeed.Load(path)
	if err != nil {
		return nil, err
	}
	for _, spec := range specs {
		for _, id := range reserved {
			if spec.InstrumentID == id {
				return nil, fmt.Errorf("legacy direct feed %s must use its existing admin setting", id)
			}
		}
	}
	return specs, nil
}

func runDirectFeeds(ctx context.Context, states []directFeedState, store *history.Store, broker *stream.Broker, observe func(domain.Tick), canonicalFrom ...time.Time) error {
	ids := make(map[string]bool)
	oneSecondIDs := make(map[string]bool)
	versions := make(map[string]string)
	canonicalIDs := make(map[string]bool)
	for _, state := range states {
		if state.Active {
			ids[state.Spec.InstrumentID] = true
			if state.Binding.EngineVersion != "" {
				versions[state.Spec.InstrumentID] = state.Binding.EngineVersion
			}
			// Canonical cutover remains restricted to the established OKX lane.
			if state.Binding.Provider == "okx" {
				canonicalIDs[state.Spec.InstrumentID] = true
			}
			if state.Spec.Record1s {
				oneSecondIDs[state.Spec.InstrumentID] = true
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// These direct adapters currently use the same certified UTC candle policy.
	// One pipeline and finalization clock for all compatible direct instruments.
	timeframes := []string{"5s", "15s", "30s", "1m", "2m", "3m", "5m", "15m", "30m", "1h"}
	if len(oneSecondIDs) > 0 {
		timeframes = append([]string{"1s"}, timeframes...)
	}
	clock, err := pipeline.NewWithOneSecondSelection(candle.NewWithUTCInstruments("okx-gold-trades-v1", ids, versions), store, timeframes, oneSecondIDs)
	if err != nil {
		return err
	}
	if len(canonicalIDs) > 0 && len(canonicalFrom) > 0 && !canonicalFrom[0].IsZero() {
		if err := clock.EnableDerivedOnlyPersistence(canonicalFrom[0], canonicalIDs); err != nil {
			return err
		}
		log.Printf("direct derived-only final persistence configured from %s", canonicalFrom[0].Format("2006-01-02"))
	}
	sink := &qruntime.MarketSink{
		Pipeline: clock, Publisher: broker, DirectInstruments: ids,
		Observer: observe, ClockDone: ctx.Done(),
	}
	// Limit simultaneous initial REST backfills; no goroutine per timeframe.
	initial := make(chan struct{}, 2)
	for _, state := range states {
		if !state.Active {
			continue
		}
		binding := state.Binding
		go func() {
			// Capture a closed-minute cutoff before live ingestion. Initial recovery
			// never waits on the live path or rewrites its current forming minute.
			cutoff := time.Now().UTC().Truncate(time.Minute)
			repairGate := make(chan struct{}, 1)
			repair := func(repairCtx context.Context, from, to time.Time) error {
				select {
				case repairGate <- struct{}{}:
				case <-repairCtx.Done():
					return repairCtx.Err()
				}
				defer func() { <-repairGate }()
				select {
				case initial <- struct{}{}:
				case <-repairCtx.Done():
					return repairCtx.Err()
				}
				defer func() { <-initial }()
				return repairDirectFeed(repairCtx, binding, store, broker, from, to, state.Spec.Record1s)
			}
			go func() {
				if err := repair(ctx, cutoff.Add(-24*time.Hour), cutoff); err != nil && ctx.Err() == nil {
					log.Printf("direct feed %s initial backfill incomplete: %v", binding.Instrument.ID, err)
				}
			}()

			handle := func(tick domain.Tick) error {
				if tick.InstrumentID != binding.Instrument.ID || tick.Provider != binding.Provider {
					return errors.New("direct adapter tick identity mismatch")
				}
				return sink.Handle(tick)
			}
			reconnect := func(ctx context.Context) error {
				to := time.Now().UTC()
				return repair(ctx, to.Add(-5*time.Minute), to)
			}
			superviseDirectFeed(ctx, binding, handle, reconnect, 3*time.Second)
		}()
	}
	return nil
}

// Restart only the failed direct adapter. Its own reconnect logic remains
// responsible for transient socket errors; this covers unexpected Run exit.
func superviseDirectFeed(ctx context.Context, binding directfeed.Binding, handle func(domain.Tick) error, repair func(context.Context) error, delay time.Duration) {
	backoff := delay
	for ctx.Err() == nil {
		started := time.Now()
		err := binding.Run(ctx, handle, repair)
		if ctx.Err() != nil {
			return
		}
		log.Printf("direct feed %s ingestion stopped; retry in %s: %v", binding.Instrument.ID, backoff, err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if time.Since(started) >= time.Minute {
			backoff = delay
		} else {
			backoff = min(backoff*2, time.Minute)
		}
		// Bound the recovery request before starting the replacement socket.
		// A slow repair must not delay the replacement indefinitely.
		repairCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := repair(repairCtx); err != nil && ctx.Err() == nil {
			log.Printf("direct feed %s restart repair incomplete: %v", binding.Instrument.ID, err)
		}
		cancel()
	}
}

func repairDirectFeed(ctx context.Context, binding directfeed.Binding, history *history.Store, broker *stream.Broker, from, to time.Time, record1s ...bool) error {
	if binding.Instrument.ID == "" {
		return errors.New("direct feed canonical instrument ID missing")
	}
	if history == nil || broker == nil {
		return errors.New("history and broker required")
	}

	// A failed history endpoint must not prevent the other canonical lane
	// from recovering. Cancellation still stops both lanes.
	var failures []error
	frames := []string{"1m", "5s"}
	if len(record1s) > 0 && record1s[0] {
		frames = append(frames, "1s")
	}
	for _, tf := range frames {
		if !binding.SupportsHistory(tf) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		start := from
		if (tf == "5s" || tf == "1s") && to.Sub(start) > 5*time.Minute {
			start = to.Add(-5 * time.Minute)
		}
		if !start.Before(to) {
			continue
		}
		if err := repairDirectLane(ctx, binding, history, broker, tf, start, to); err != nil {
			failures = append(failures, fmt.Errorf("direct feed %s backfill: %w", tf, err))
		}
	}
	return errors.Join(failures...)
}

func repairDirectLane(ctx context.Context, binding directfeed.Binding, store *history.Store, broker *stream.Broker, tf string, start, to time.Time) error {
	bars, err := binding.History(ctx, tf, start, to)
	if err != nil {
		return err
	}
	step, err := candle.ParseTimeframe(tf)
	if err != nil || step <= 0 {
		return errors.New("invalid direct repair timeframe")
	}
	// Validate the entire response before committing any batch.
	for _, bar := range bars {
		if bar.InstrumentID != binding.Instrument.ID || bar.Timeframe != tf ||
			bar.AuthorityProvider != binding.Provider || !bar.Final ||
			bar.OpenTime.Before(start) || !bar.OpenTime.Before(to) || bar.CloseTime.After(to) ||
			!bar.OpenTime.Equal(bar.OpenTime.Truncate(step)) ||
			!bar.CloseTime.Equal(bar.OpenTime.Add(step)) ||
			(bar.Quality != domain.QualityGood && bar.Quality != domain.QualityRecovered) {
			return errors.New("direct history returned mismatched or unconfirmed bar")
		}
		if !pipeline.ValidHistoricalPrices(bar) {
			return errors.New("direct history returned invalid OHLCV")
		}
	}
	if len(bars) == 0 {
		return nil
	}
	previous, err := store.LoadRange(binding.Instrument.ID, tf, start, to)
	if err != nil {
		return err
	}
	byOpen := make(map[int64]domain.Bar, len(previous))
	for _, prior := range previous {
		byOpen[prior.OpenTime.UnixMilli()] = prior
	}
	changed := false
	// If a later batch fails, earlier durable records still need resync.
	defer func() {
		if changed {
			broker.PublishResync(binding.Instrument.ID, tf, binding.Provider+"_history_repair")
		}
	}()
	batch := make([]domain.Bar, 0, history.MaxRecoveryBatch)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := store.AppendRecoveryBatch(batch); err != nil {
			return err
		}
		changed = true
		batch = batch[:0]
		return nil
	}
	for _, bar := range bars {
		key := bar.OpenTime.UnixMilli()
		if prior, ok := byOpen[key]; ok {
			if prior.Final && prior.Open == bar.Open && prior.High == bar.High &&
				prior.Low == bar.Low && prior.Close == bar.Close && prior.Volume == bar.Volume &&
				prior.CloseTime.Equal(bar.CloseTime) && prior.AuthorityProvider == bar.AuthorityProvider &&
				prior.VolumeSource == bar.VolumeSource && prior.VolumeStatus == bar.VolumeStatus &&
				(prior.Quality == domain.QualityGood || prior.Quality == domain.QualityRecovered) {
				continue
			}
			if prior.Revision == ^uint32(0) {
				return errors.New("direct feed candle revision overflow")
			}
			bar.Revision = prior.Revision + 1
			bar.Corrected = true
			bar.CorrectedAt = time.Now().UTC()
		} else {
			bar.Revision = 1
		}
		if len(batch) == history.MaxRecoveryBatch || (len(batch) > 0 &&
			!batch[0].OpenTime.UTC().Truncate(24*time.Hour).Equal(bar.OpenTime.UTC().Truncate(24*time.Hour))) {
			if err := flush(); err != nil {
				return err
			}
		}
		batch = append(batch, bar)
		byOpen[key] = bar
	}
	return flush()
}
