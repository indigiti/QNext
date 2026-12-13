package upstox

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
	"github.com/indigiti/QNext/services/market-core/internal/marketconfig"
	"github.com/indigiti/QNext/services/market-core/internal/retention"
	"github.com/indigiti/QNext/services/market-core/internal/volumeledger"
)

var ErrHistoricalRepairRunning = errors.New("historical repair is already running")

type HistoricalRangeFetcher interface {
	FetchRange(
		context.Context,
		string,
		string,
		time.Time,
		time.Time,
	) ([]ProviderCandle, error)
	FetchWeeklyRange(
		context.Context,
		string,
		string,
		time.Time,
		time.Time,
	) ([]ProviderCandle, error)
	FetchMonthlyRange(
		context.Context,
		string,
		string,
		time.Time,
		time.Time,
	) ([]ProviderCandle, error)
}

type HistoricalRepairStore interface {
	LoadRange(instrumentID, timeframe string, from, to time.Time) ([]domain.Bar, error)
	AppendBar(domain.Bar) error
}

// Batch-capable history implementations acknowledge bounded same-partition
// writes durably. Legacy readers/writers keep the single-record path.
type historicalRepairBatchWriter interface {
	AppendRecoveryBatch([]domain.Bar) error
}

const historicalRepairBatchLimit = 128

type HistoricalRepairResync interface {
	PublishResync(instrumentID, timeframe, reason string)
}

type HistoricalRepairRequest struct {
	Days    int      `json:"days"`
	Markets []string `json:"markets,omitempty"`
	Reason  string   `json:"reason,omitempty"`
	// IntradayOnly avoids weekly/monthly provider calls for daily automation.
	IntradayOnly bool `json:"intraday_only,omitempty"`
}

type HistoricalRepairCounts struct {
	Scanned   uint64 `json:"scanned"`
	Missing   uint64 `json:"missing"`
	Corrected uint64 `json:"corrected"`
	Unchanged uint64 `json:"unchanged"`
}

type HistoricalRepairMarketResult struct {
	Symbol       string                            `json:"symbol"`
	InstrumentID string                            `json:"instrument_id"`
	ProviderKey  string                            `json:"provider_key"`
	Timeframes   map[string]HistoricalRepairCounts `json:"timeframes"`
}

type HistoricalRepairResult struct {
	Days          int                            `json:"days"`
	Markets       []HistoricalRepairMarketResult `json:"markets"`
	StartedAtMS   int64                          `json:"started_at_ms"`
	CompletedAtMS int64                          `json:"completed_at_ms"`
	Reason        string                         `json:"reason,omitempty"`
}

type HistoricalRepairStatus struct {
	Running       bool                    `json:"running"`
	Days          int                     `json:"days,omitempty"`
	Reason        string                  `json:"reason,omitempty"`
	StartedAtMS   int64                   `json:"started_at_ms,omitempty"`
	CompletedAtMS int64                   `json:"completed_at_ms,omitempty"`
	LastError     string                  `json:"last_error,omitempty"`
	LastResult    *HistoricalRepairResult `json:"last_result,omitempty"`
}

type HistoricalRepairer struct {
	Client      HistoricalRangeFetcher
	AccessToken string
	History     HistoricalRepairStore
	Ledger      *volumeledger.Ledger
	Calendars   *marketcalendar.Registry
	Markets     []marketconfig.MarketConfig
	Timeframes  []string
	Resync      HistoricalRepairResync
	Now         func() time.Time

	runMu    sync.Mutex
	statusMu sync.RWMutex
	status   HistoricalRepairStatus
}

func (r *HistoricalRepairer) Repair(
	ctx context.Context,
	request HistoricalRepairRequest,
) (HistoricalRepairResult, error) {
	if r == nil || r.Client == nil || r.History == nil || r.Calendars == nil {
		return HistoricalRepairResult{}, errors.New("historical repair is not configured")
	}
	if !validRepairDays(request.Days) {
		return HistoricalRepairResult{}, errors.New("historical repair days must be one of 3, 7, 15, or 30")
	}
	if !r.runMu.TryLock() {
		return HistoricalRepairResult{}, ErrHistoricalRepairRunning
	}
	defer r.runMu.Unlock()

	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	current := now().UTC()

	location, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		return HistoricalRepairResult{}, err
	}
	localNow := current.In(location)
	localStart := time.Date(
		localNow.Year(), localNow.Month(), localNow.Day(),
		0, 0, 0, 0, location,
	).AddDate(0, 0, -(request.Days - 1))
	from := localStart.UTC()
	if retention.Enabled() && from.Before(retention.Cutoff(current)) {
		from = retention.Cutoff(current)
	}
	to := current

	selected, err := r.selectMarkets(request.Markets)
	if err != nil {
		return HistoricalRepairResult{}, err
	}

	result := HistoricalRepairResult{
		Days:        request.Days,
		Markets:     make([]HistoricalRepairMarketResult, 0, len(selected)),
		StartedAtMS: current.UnixMilli(),
		Reason:      strings.TrimSpace(request.Reason),
	}
	r.setRunning(result)

	var failures []error
	for _, market := range selected {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}

		marketResult := HistoricalRepairMarketResult{
			Symbol:       market.Symbol,
			InstrumentID: market.Underlying.InstrumentID,
			ProviderKey:  market.Underlying.ProviderKey,
			Timeframes:   make(map[string]HistoricalRepairCounts, 3),
		}

		err := func() error {
			providerCandles, err := r.Client.FetchRange(
				ctx,
				r.AccessToken,
				market.Underlying.ProviderKey,
				from,
				to,
			)
			if err != nil {
				wrapped := fmt.Errorf("repair %s 1m source: %w", market.Symbol, err)
				return wrapped
			}

			oneMinute := make([]domain.Bar, 0, len(providerCandles))
			for _, candle := range providerCandles {
				if candle.OpenTime.Add(time.Minute).After(to) {
					continue
				}
				oneMinute = append(oneMinute, providerBar(
					market.Underlying.InstrumentID,
					"1m",
					candle,
					time.Minute,
				))
			}

			counts, changed, err := r.repairIndexSourceBars(from, to, oneMinute)
			if err != nil {
				wrapped := fmt.Errorf("repair %s 1m: %w", market.Symbol, err)
				return wrapped
			}
			marketResult.Timeframes["1m"] = counts
			if changed && r.Resync != nil {
				r.Resync.PublishResync(market.Underlying.InstrumentID, "1m", "historical_repair")
			}
			// Reconstruct minute futures volume from the independent journal
			// before any higher timeframe rollups consume canonical 1m bars.
			if r.Ledger != nil {
				if _, reconcileErr := r.Ledger.Reconcile(r.History, r.Resync,
					market.Underlying.InstrumentID, []string{"1m"}, from, to); reconcileErr != nil {
					return reconcileErr
				}
			}

			canonical1m, err := r.History.LoadRange(
				market.Underlying.InstrumentID,
				"1m",
				from,
				to,
			)
			if err != nil {
				wrapped := fmt.Errorf("load repaired %s 1m: %w", market.Symbol, err)
				return wrapped
			}

			definition, ok := r.Calendars.Definition(market.CalendarID)
			if !ok {
				wrapped := fmt.Errorf("calendar %s is not registered", market.CalendarID)
				return wrapped
			}

			for _, target := range []struct {
				minutes   int
				timeframe string
			}{
				{2, "2m"}, {3, "3m"}, {5, "5m"}, {10, "10m"},
				{15, "15m"}, {30, "30m"}, {45, "45m"},
				{60, "1h"}, {120, "2h"}, {180, "3h"}, {240, "4h"},
			} {
				if !r.timeframeEnabled(target.timeframe) {
					continue
				}
				rollups, err := aggregateMinuteBars(
					canonical1m,
					target.minutes,
					target.timeframe,
					definition,
					to,
				)
				if err != nil {
					wrapped := fmt.Errorf("aggregate %s %s: %w", market.Symbol, target.timeframe, err)
					return wrapped
				}
				counts, changed, err := r.repairBars(from, to, rollups)
				if err != nil {
					wrapped := fmt.Errorf("repair %s %s: %w", market.Symbol, target.timeframe, err)
					return wrapped
				}
				marketResult.Timeframes[target.timeframe] = counts
				if changed && r.Resync != nil {
					r.Resync.PublishResync(
						market.Underlying.InstrumentID,
						target.timeframe,
						"historical_repair",
					)
				}
			}

			if r.timeframeEnabled("1D") {
				daily := aggregateDailyBars(canonical1m, definition, to)
				counts, changed, err = r.repairBars(from, to, daily)
				if err != nil {
					wrapped := fmt.Errorf("repair %s 1D: %w", market.Symbol, err)
					return wrapped
				}
				marketResult.Timeframes["1D"] = counts
				if changed && r.Resync != nil {
					r.Resync.PublishResync(market.Underlying.InstrumentID, "1D", "historical_repair")
				}
			}

			if !request.IntradayOnly && r.timeframeEnabled("1W") {
				weeklySource, err := r.Client.FetchWeeklyRange(
					ctx,
					r.AccessToken,
					market.Underlying.ProviderKey,
					from.AddDate(0, 0, -7),
					to,
				)
				if err != nil {
					wrapped := fmt.Errorf("repair %s weekly source: %w", market.Symbol, err)
					return wrapped
				}
				weekly := providerCalendarBars(
					market.Underlying.InstrumentID,
					"1W",
					weeklySource,
					to,
				)
				counts, changed, err = r.repairIndexSourceBars(from, to, weekly)
				if err != nil {
					wrapped := fmt.Errorf("repair %s 1W: %w", market.Symbol, err)
					return wrapped
				}
				marketResult.Timeframes["1W"] = counts
				if changed && r.Resync != nil {
					r.Resync.PublishResync(market.Underlying.InstrumentID, "1W", "historical_repair")
				}
			}

			if !request.IntradayOnly && r.anyTimeframeEnabled("1M", "3M", "6M", "12M") {
				monthlySource, err := r.Client.FetchMonthlyRange(
					ctx,
					r.AccessToken,
					market.Underlying.ProviderKey,
					from.AddDate(-1, 0, 0),
					to,
				)
				if err != nil {
					wrapped := fmt.Errorf("repair %s monthly source: %w", market.Symbol, err)
					return wrapped
				}
				monthly := providerMonthlyBars(market.Underlying.InstrumentID, monthlySource, to)
				counts, changed, err = r.repairIndexSourceBars(from, to, monthly)
				if err != nil {
					wrapped := fmt.Errorf("repair %s 1M: %w", market.Symbol, err)
					return wrapped
				}
				if r.timeframeEnabled("1M") {
					marketResult.Timeframes["1M"] = counts
					if changed && r.Resync != nil {
						r.Resync.PublishResync(market.Underlying.InstrumentID, "1M", "historical_repair")
					}
				}

				canonicalMonthly, err := r.History.LoadRange(
					market.Underlying.InstrumentID,
					"1M",
					from.AddDate(-1, 0, 0),
					to,
				)
				if err != nil {
					wrapped := fmt.Errorf("load repaired %s 1M: %w", market.Symbol, err)
					return wrapped
				}
				for _, timeframe := range []string{"3M", "6M", "12M"} {
					if !r.timeframeEnabled(timeframe) {
						continue
					}
					rollups := aggregateCalendarBars(canonicalMonthly, timeframe, to)
					counts, changed, err := r.repairBars(from, to, rollups)
					if err != nil {
						wrapped := fmt.Errorf("repair %s %s: %w", market.Symbol, timeframe, err)
						return wrapped
					}
					marketResult.Timeframes[timeframe] = counts
					if changed && r.Resync != nil {
						r.Resync.PublishResync(
							market.Underlying.InstrumentID,
							timeframe,
							"historical_repair",
						)
					}
				}
			}

			// Reconcile existing canonical subminute price buckets only.
			// 1m provider history cannot be split into invented 15s volume.
			if r.Ledger != nil {
				if _, reconcileErr := r.Ledger.Reconcile(r.History, r.Resync,
					market.Underlying.InstrumentID, []string{"5s", "15s", "30s"}, from, to); reconcileErr != nil {
					return reconcileErr
				}
			}
			return nil
		}()
		result.Markets = append(result.Markets, marketResult)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", market.Symbol, err))
		}
	}

	result.CompletedAtMS = now().UTC().UnixMilli()
	err = errors.Join(failures...)
	r.finish(result, err)
	return result, err
}

func (r *HistoricalRepairer) timeframeEnabled(timeframe string) bool {
	if len(r.Timeframes) == 0 {
		return true
	}
	for _, enabled := range r.Timeframes {
		if enabled == timeframe {
			return true
		}
	}
	return false
}

func (r *HistoricalRepairer) anyTimeframeEnabled(timeframes ...string) bool {
	for _, timeframe := range timeframes {
		if r.timeframeEnabled(timeframe) {
			return true
		}
	}
	return false
}

func (r *HistoricalRepairer) Status() HistoricalRepairStatus {
	if r == nil {
		return HistoricalRepairStatus{}
	}
	r.statusMu.RLock()
	defer r.statusMu.RUnlock()
	status := r.status
	if r.status.LastResult != nil {
		copyResult := *r.status.LastResult
		copyResult.Markets = append([]HistoricalRepairMarketResult(nil), r.status.LastResult.Markets...)
		status.LastResult = &copyResult
	}
	return status
}

func (r *HistoricalRepairer) selectMarkets(requested []string) ([]marketconfig.MarketConfig, error) {
	if len(requested) == 0 {
		result := make([]marketconfig.MarketConfig, len(r.Markets))
		copy(result, r.Markets)
		return result, nil
	}
	wanted := make(map[string]bool, len(requested))
	for _, symbol := range requested {
		key := strings.ToUpper(strings.TrimSpace(symbol))
		if key == "" {
			return nil, errors.New("historical repair market cannot be empty")
		}
		wanted[key] = true
	}
	result := make([]marketconfig.MarketConfig, 0, len(wanted))
	for _, market := range r.Markets {
		key := strings.ToUpper(strings.TrimSpace(market.Symbol))
		if wanted[key] {
			result = append(result, market)
			delete(wanted, key)
		}
	}
	if len(wanted) > 0 {
		return nil, errors.New("historical repair requested an inactive or unknown market")
	}
	return result, nil
}

// repairIndexSourceBars treats provider index candles as PRICE authority only.
// Cash indices do not trade: their provider-candle volume must never overwrite
// the separately sourced futures-volume proxy in canonical QNext history.
func (r *HistoricalRepairer) repairIndexSourceBars(
	from time.Time,
	to time.Time,
	candidates []domain.Bar,
) (HistoricalRepairCounts, bool, error) {
	return r.repairBarsWithVolumePolicy(from, to, candidates, true)
}

func (r *HistoricalRepairer) repairBars(
	from time.Time,
	to time.Time,
	candidates []domain.Bar,
) (HistoricalRepairCounts, bool, error) {
	return r.repairBarsWithVolumePolicy(from, to, candidates, false)
}

func (r *HistoricalRepairer) repairBarsWithVolumePolicy(
	from time.Time,
	to time.Time,
	candidates []domain.Bar,
	cashIndexPriceOnly bool,
) (HistoricalRepairCounts, bool, error) {
	filtered := make([]domain.Bar, 0, len(candidates))
	for _, candidate := range candidates {
		if retention.Enabled() && retention.FullyExpired(candidate.Timeframe, candidate.OpenTime, time.Now()) {
			continue
		}
		if candidate.CloseTime.After(from) && !candidate.CloseTime.After(to) {
			filtered = append(filtered, candidate)
		}
	}
	counts := HistoricalRepairCounts{Scanned: uint64(len(filtered))}
	if len(filtered) == 0 {
		return counts, false, nil
	}

	instrumentID := filtered[0].InstrumentID
	timeframe := filtered[0].Timeframe
	loadFrom := from
	for _, candidate := range filtered {
		if candidate.OpenTime.Before(loadFrom) {
			loadFrom = candidate.OpenTime
		}
	}
	existing, err := r.History.LoadRange(instrumentID, timeframe, loadFrom, to)
	if err != nil {
		return counts, false, err
	}
	byOpen := make(map[int64]domain.Bar, len(existing))
	for _, bar := range existing {
		byOpen[bar.OpenTime.UnixMilli()] = bar
	}

	changed := false
	batchWriter, canBatch := r.History.(historicalRepairBatchWriter)
	var pending []domain.Bar
	var missing, corrected uint64
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		if err := batchWriter.AppendRecoveryBatch(pending); err != nil {
			return err
		}
		counts.Missing += missing
		counts.Corrected += corrected
		changed = true
		pending = pending[:0]
		missing, corrected = 0, 0
		return nil
	}
	write := func(bar domain.Bar, correction bool) error {
		if !canBatch {
			if err := r.History.AppendBar(bar); err != nil {
				return err
			}
			if correction {
				counts.Corrected++
			} else {
				counts.Missing++
			}
			changed = true
			return nil
		}
		if len(pending) > 0 {
			first := pending[0]
			if len(pending) == historicalRepairBatchLimit || first.InstrumentID != bar.InstrumentID ||
				first.Timeframe != bar.Timeframe || !first.OpenTime.UTC().Truncate(24*time.Hour).Equal(bar.OpenTime.UTC().Truncate(24*time.Hour)) {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		pending = append(pending, bar)
		if correction {
			corrected++
		} else {
			missing++
		}
		return nil
	}
	for _, candidate := range filtered {
		previous, ok := byOpen[candidate.OpenTime.UnixMilli()]
		if cashIndexPriceOnly {
			// Only an existing QNext futures-proxy observation may authorize
			// index candle volume. Missing proxy data stays zero/unknown;
			// an index history response must not invent volume.
			candidate.Volume = 0
			candidate.VolumeSource, candidate.VolumeStatus = "", "UNKNOWN"
			if ok {
				candidate.Volume = previous.Volume
				candidate.VolumeSource = previous.VolumeSource
				candidate.VolumeStatus = previous.VolumeStatus
			}
		}
		if !ok {
			candidate.Revision = 0
			candidate.Recovered = true
			candidate.Quality = domain.QualityRecovered
			if err := write(candidate, false); err != nil {
				return counts, changed, err
			}
			byOpen[candidate.OpenTime.UnixMilli()] = candidate
			continue
		}

		if sameHistoricalBar(previous, candidate) {
			counts.Unchanged++
			continue
		}

		candidate.Revision = previous.Revision + 1
		candidate.Recovered = true
		candidate.Corrected = true
		candidate.CorrectedAt = time.Now().UTC()
		candidate.Quality = domain.QualityRecovered
		if r.Now != nil {
			candidate.CorrectedAt = r.Now().UTC()
		}
		if err := write(candidate, true); err != nil {
			return counts, changed, err
		}
		byOpen[candidate.OpenTime.UnixMilli()] = candidate
	}
	if err := flush(); err != nil {
		return counts, changed, err
	}
	return counts, changed, nil
}

func providerBar(
	instrumentID string,
	timeframe string,
	candle ProviderCandle,
	duration time.Duration,
) domain.Bar {
	return domain.Bar{
		InstrumentID:        instrumentID,
		Timeframe:           timeframe,
		OpenTime:            candle.OpenTime.UTC(),
		CloseTime:           candle.OpenTime.UTC().Add(duration),
		Open:                candle.Open,
		High:                candle.High,
		Low:                 candle.Low,
		Close:               candle.Close,
		Volume:              candle.Volume,
		Final:               true,
		AuthorityProvider:   ProviderName,
		Quality:             domain.QualityRecovered,
		Recovered:           true,
		CandleEngineVersion: "historical-repair-v1",
	}
}

func aggregateMinuteBars(
	bars []domain.Bar,
	interval int,
	timeframe string,
	definition marketcalendar.Definition,
	now time.Time,
) ([]domain.Bar, error) {
	if interval <= 1 || interval > 240 {
		return nil, errors.New("historical intraday rollup interval must be between 2 and 240 minutes")
	}
	location, err := time.LoadLocation(definition.Timezone)
	if err != nil {
		return nil, err
	}

	// Store.LoadRange already returns sorted history. Avoid copying and
	// sorting the same canonical minutes for each of eleven target lanes.
	sorted := orderedHistoricalBars(bars)

	type bucket struct {
		start time.Time
		bars  []domain.Bar
	}
	buckets := make(map[int64]*bucket)

	for _, bar := range sorted {
		if !bar.Final || bar.Timeframe != "1m" {
			continue
		}
		local := bar.OpenTime.In(location)
		dateKey := local.Format("2006-01-02")
		if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
			continue
		}
		if _, closed := definition.ClosedDates[dateKey]; closed {
			continue
		}

		sessionOpen := time.Date(
			local.Year(), local.Month(), local.Day(),
			definition.RegularOpen.Hour, definition.RegularOpen.Minute,
			0, 0, location,
		)
		sessionClose := time.Date(
			local.Year(), local.Month(), local.Day(),
			definition.RegularCloseOn(local).Hour, definition.RegularCloseOn(local).Minute,
			0, 0, location,
		)
		if local.Before(sessionOpen) || !local.Before(sessionClose) {
			continue
		}

		minutes := int(local.Sub(sessionOpen) / time.Minute)
		groupStart := sessionOpen.Add(
			time.Duration((minutes/interval)*interval) * time.Minute,
		).UTC()
		key := groupStart.UnixMilli()
		if buckets[key] == nil {
			buckets[key] = &bucket{start: groupStart}
		}
		buckets[key].bars = append(buckets[key].bars, bar)
	}

	keys := make([]int64, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	result := make([]domain.Bar, 0, len(keys))
	for _, key := range keys {
		group := buckets[key]
		groupStartLocal := group.start.In(location)
		sessionClose := time.Date(
			groupStartLocal.Year(), groupStartLocal.Month(), groupStartLocal.Day(),
			definition.RegularCloseOn(groupStartLocal).Hour, definition.RegularCloseOn(groupStartLocal).Minute,
			0, 0, location,
		).UTC()
		closeTime := group.start.Add(time.Duration(interval) * time.Minute)
		if closeTime.After(sessionClose) {
			closeTime = sessionClose
		}
		if !completeHistoricalMinutes(group.bars, group.start, closeTime) || closeTime.After(now.UTC()) {
			continue
		}

		first := group.bars[0]
		last := group.bars[len(group.bars)-1]
		high := first.High
		low := first.Low
		volume := float64(0)
		for _, bar := range group.bars {
			if bar.High > high {
				high = bar.High
			}
			if bar.Low < low {
				low = bar.Low
			}
			volume += bar.Volume
		}

		volumeSource, volumeStatus := historicalVolumeProvenance(group.bars)
		result = append(result, domain.Bar{
			InstrumentID:        first.InstrumentID,
			Timeframe:           timeframe,
			OpenTime:            group.start,
			CloseTime:           closeTime,
			Open:                first.Open,
			High:                high,
			Low:                 low,
			Close:               last.Close,
			Volume:              volume,
			VolumeSource:        volumeSource,
			VolumeStatus:        volumeStatus,
			Final:               true,
			AuthorityProvider:   ProviderName,
			Quality:             domain.QualityRecovered,
			Recovered:           true,
			CandleEngineVersion: "historical-rollup-v1",
		})
	}
	return result, nil
}

// Read-only fast path for already sorted canonical history. Never mutate
// caller-owned history, and retain support for unordered diagnostic inputs.
func orderedHistoricalBars(bars []domain.Bar) []domain.Bar {
	less := func(i, j int) bool { return bars[i].OpenTime.Before(bars[j].OpenTime) }
	if sort.SliceIsSorted(bars, less) {
		return bars
	}
	result := append([]domain.Bar(nil), bars...)
	sort.SliceStable(result, func(i, j int) bool { return result[i].OpenTime.Before(result[j].OpenTime) })
	return result
}

func completeHistoricalMinutes(group []domain.Bar, open, closeAt time.Time) bool {
	width := closeAt.Sub(open)
	if width <= 0 || width%time.Minute != 0 || len(group) == 0 || len(group) != int(width/time.Minute) {
		return false
	}
	for i, bar := range group {
		at := open.Add(time.Duration(i) * time.Minute)
		if !bar.Final || bar.Timeframe != "1m" || bar.InstrumentID != group[0].InstrumentID ||
			bar.InstrumentID == "" || !bar.OpenTime.Equal(at) || !bar.CloseTime.Equal(at.Add(time.Minute)) {
			return false
		}
	}
	return true
}

func aggregateDailyBars(
	bars []domain.Bar,
	definition marketcalendar.Definition,
	now time.Time,
) []domain.Bar {
	location, err := time.LoadLocation(definition.Timezone)
	if err != nil {
		return nil
	}
	byDay := make(map[string][]domain.Bar)
	for _, bar := range orderedHistoricalBars(bars) {
		if !bar.Final || bar.Timeframe != "1m" {
			continue
		}
		local := bar.OpenTime.In(location)
		key := local.Format("2006-01-02")
		byDay[key] = append(byDay[key], bar)
	}

	keys := make([]string, 0, len(byDay))
	for key := range byDay {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	result := make([]domain.Bar, 0, len(keys))
	for _, key := range keys {
		group := byDay[key]
		if len(group) == 0 {
			continue
		}
		local := group[0].OpenTime.In(location)
		if key < definition.SupportedFrom || key >= definition.SupportedTo ||
			local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
			continue
		}
		if _, closed := definition.ClosedDates[key]; closed {
			continue
		}
		sessionOpen := time.Date(
			local.Year(), local.Month(), local.Day(),
			definition.RegularOpen.Hour, definition.RegularOpen.Minute,
			0, 0, location,
		)
		sessionClose := time.Date(
			local.Year(), local.Month(), local.Day(),
			definition.RegularCloseOn(local).Hour, definition.RegularCloseOn(local).Minute,
			0, 0, location,
		)
		if !completeHistoricalMinutes(group, sessionOpen, sessionClose) || sessionClose.After(now.In(location)) {
			continue
		}

		openTime := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location).UTC()
		closeTime := openTime.In(location).AddDate(0, 0, 1).UTC()
		result = append(result, aggregateBarGroup(group, "1D", openTime, closeTime))
	}
	return result
}

func providerCalendarBars(
	instrumentID string,
	timeframe string,
	candles []ProviderCandle,
	now time.Time,
) []domain.Bar {
	location := time.FixedZone("IST", 5*60*60+30*60)
	result := make([]domain.Bar, 0, len(candles))
	for _, candle := range candles {
		local := candle.OpenTime.In(location)
		var openTime, closeTime time.Time
		switch timeframe {
		case "1W":
			day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
			offset := (int(day.Weekday()) + 6) % 7
			openTime = day.AddDate(0, 0, -offset)
			closeTime = openTime.AddDate(0, 0, 7)
		default:
			continue
		}
		if closeTime.After(now.In(location)) {
			continue
		}
		result = append(result, domain.Bar{
			InstrumentID:        instrumentID,
			Timeframe:           timeframe,
			OpenTime:            openTime.UTC(),
			CloseTime:           closeTime.UTC(),
			Open:                candle.Open,
			High:                candle.High,
			Low:                 candle.Low,
			Close:               candle.Close,
			Volume:              candle.Volume,
			Final:               true,
			AuthorityProvider:   ProviderName,
			Quality:             domain.QualityRecovered,
			Recovered:           true,
			CandleEngineVersion: "historical-calendar-v1",
		})
	}
	return result
}

func providerMonthlyBars(
	instrumentID string,
	candles []ProviderCandle,
	now time.Time,
) []domain.Bar {
	location := time.FixedZone("IST", 5*60*60+30*60)
	result := make([]domain.Bar, 0, len(candles))
	for _, candle := range candles {
		local := candle.OpenTime.In(location)
		openTime := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, location)
		closeTime := openTime.AddDate(0, 1, 0)
		if closeTime.After(now.In(location)) {
			continue
		}
		result = append(result, domain.Bar{
			InstrumentID:        instrumentID,
			Timeframe:           "1M",
			OpenTime:            openTime.UTC(),
			CloseTime:           closeTime.UTC(),
			Open:                candle.Open,
			High:                candle.High,
			Low:                 candle.Low,
			Close:               candle.Close,
			Volume:              candle.Volume,
			Final:               true,
			AuthorityProvider:   ProviderName,
			Quality:             domain.QualityRecovered,
			Recovered:           true,
			CandleEngineVersion: "historical-monthly-v1",
		})
	}
	return result
}

func aggregateCalendarBars(
	bars []domain.Bar,
	timeframe string,
	now time.Time,
) []domain.Bar {
	location := time.FixedZone("IST", 5*60*60+30*60)
	type bucket struct {
		open  time.Time
		close time.Time
		bars  []domain.Bar
	}
	buckets := make(map[int64]*bucket)

	for _, bar := range bars {
		if !bar.Final {
			continue
		}
		local := bar.OpenTime.In(location)
		var open, close time.Time
		switch timeframe {
		case "1W":
			day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
			offset := (int(day.Weekday()) + 6) % 7
			open = day.AddDate(0, 0, -offset)
			close = open.AddDate(0, 0, 7)
		case "3M", "6M", "12M":
			months, _ := strconv.Atoi(strings.TrimSuffix(timeframe, "M"))
			startMonth := ((int(local.Month())-1)/months)*months + 1
			open = time.Date(local.Year(), time.Month(startMonth), 1, 0, 0, 0, 0, location)
			close = open.AddDate(0, months, 0)
		default:
			continue
		}
		key := open.UnixMilli()
		if buckets[key] == nil {
			buckets[key] = &bucket{open: open.UTC(), close: close.UTC()}
		}
		buckets[key].bars = append(buckets[key].bars, bar)
	}

	keys := make([]int64, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	result := make([]domain.Bar, 0, len(keys))
	for _, key := range keys {
		group := buckets[key]
		if group.close.After(now.UTC()) || len(group.bars) == 0 {
			continue
		}
		sort.Slice(group.bars, func(i, j int) bool { return group.bars[i].OpenTime.Before(group.bars[j].OpenTime) })
		// Provider weekly history remains independently authoritative. Daily
		// reconstruction needs an explicit exchange calendar and complete
		// session coverage; never emit a partial week from this monthly lane.
		if timeframe == "1W" {
			continue
		}
		months, _ := strconv.Atoi(strings.TrimSuffix(timeframe, "M"))
		if !completeHistoricalMonths(group.bars, group.open, months, location) {
			continue
		}
		result = append(result, aggregateBarGroup(group.bars, timeframe, group.open, group.close))
	}
	return result
}

// A matching count is not sufficient: a duplicate January can hide a
// missing February. Require exactly the canonical month boundaries.
func completeHistoricalMonths(group []domain.Bar, open time.Time, months int, location *time.Location) bool {
	if months <= 0 || len(group) != months {
		return false
	}
	for i, bar := range group {
		at := open.In(location).AddDate(0, i, 0)
		if !bar.Final || bar.Timeframe != "1M" || bar.InstrumentID != group[0].InstrumentID ||
			bar.InstrumentID == "" || !bar.OpenTime.Equal(at) || !bar.CloseTime.Equal(at.AddDate(0, 1, 0)) {
			return false
		}
	}
	return true
}

func aggregateBarGroup(
	group []domain.Bar,
	timeframe string,
	openTime time.Time,
	closeTime time.Time,
) domain.Bar {
	first := group[0]
	last := group[len(group)-1]
	high := first.High
	low := first.Low
	volume := float64(0)
	for _, bar := range group {
		if bar.High > high {
			high = bar.High
		}
		if bar.Low < low {
			low = bar.Low
		}
		volume += bar.Volume
	}
	return domain.Bar{
		InstrumentID:        first.InstrumentID,
		Timeframe:           timeframe,
		OpenTime:            openTime.UTC(),
		CloseTime:           closeTime.UTC(),
		Open:                first.Open,
		High:                high,
		Low:                 low,
		Close:               last.Close,
		Volume:              volume,
		Final:               true,
		AuthorityProvider:   ProviderName,
		Quality:             domain.QualityRecovered,
		Recovered:           true,
		CandleEngineVersion: "historical-rollup-v2",
	}
}

// Preserve explicit provenance only when the contributing volume units agree.
// Zero-volume children without a source do not establish a competing unit.
func historicalVolumeProvenance(bars []domain.Bar) (string, string) {
	var source, status string
	for _, bar := range bars {
		if bar.VolumeSource == "" {
			if bar.Volume != 0 {
				return "", "UNKNOWN"
			}
			continue
		}
		if source == "" {
			source, status = bar.VolumeSource, bar.VolumeStatus
		} else if source != bar.VolumeSource || status != bar.VolumeStatus {
			return "", "UNKNOWN"
		}
	}
	if source == "" {
		return "", "UNKNOWN"
	}
	return source, status
}

func sameHistoricalBar(a, b domain.Bar) bool {
	return closeFloat(a.Open, b.Open) &&
		closeFloat(a.High, b.High) &&
		closeFloat(a.Low, b.Low) &&
		closeFloat(a.Close, b.Close) &&
		closeFloat(a.Volume, b.Volume) &&
		(b.VolumeSource == "" || (a.VolumeSource == b.VolumeSource && a.VolumeStatus == b.VolumeStatus)) &&
		a.Final == b.Final
}

func closeFloat(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

func validRepairDays(days int) bool {
	switch days {
	case 3, 7, 15, 30:
		return true
	default:
		return false
	}
}

func (r *HistoricalRepairer) setRunning(result HistoricalRepairResult) {
	r.statusMu.Lock()
	defer r.statusMu.Unlock()
	r.status = HistoricalRepairStatus{
		Running:     true,
		Days:        result.Days,
		Reason:      result.Reason,
		StartedAtMS: result.StartedAtMS,
	}
}

func (r *HistoricalRepairer) finish(result HistoricalRepairResult, err error) {
	r.statusMu.Lock()
	defer r.statusMu.Unlock()
	resultCopy := result
	r.status.Running = false
	r.status.CompletedAtMS = result.CompletedAtMS
	if result.CompletedAtMS == 0 {
		r.status.CompletedAtMS = time.Now().UTC().UnixMilli()
	}
	r.status.LastError = ""
	if err != nil {
		r.status.LastError = err.Error()
	}
	r.status.LastResult = &resultCopy
}
