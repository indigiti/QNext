package candle

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/marketcalendar"
)

var ErrLateTick = errors.New("tick belongs to an already closed candle")

// ErrOutsideSession is returned for intraday buckets outside the regular
// NSE/BSE trading window. This must never be treated as a provider failure.
var ErrOutsideSession = errors.New("tick is outside the regular trading session")

var indiaLocation = time.FixedZone("IST", 5*60*60+30*60)

// RegularSessionBounds returns the existing candle engine's 09:15–15:30 IST
// regular-session boundary for the calendar date containing at. Specialized
// sessions require a separate, explicitly configured exchange calendar.
func RegularSessionBounds(at time.Time) (time.Time, time.Time) {
	local := at.In(indiaLocation)
	open := time.Date(local.Year(), local.Month(), local.Day(), 9, 15, 0, 0, indiaLocation)
	closeAt := time.Date(local.Year(), local.Month(), local.Day(), 15, 30, 0, 0, indiaLocation)
	return open.UTC(), closeAt.UTC()
}

// InRegularSession uses a half-open interval: the 15:29:55 5s bar is valid,
// but a price update timestamped exactly 15:30:00 is not a new candle.
func InRegularSession(at time.Time) bool {
	if at.IsZero() {
		return false
	}
	open, closeAt := RegularSessionBounds(at)
	return !at.Before(open) && at.Before(closeAt)
}

// QNext SYN and SYN+ are option-derived prices and follow the equity
// date-versioned derivatives session, not their cash-index underlying's
// 09:15–15:30 session. The cash index itself must not create phantom ticks.
func SyntheticDerivative(instrumentID string) bool {
	id := strings.ToUpper(strings.TrimSpace(instrumentID))
	return strings.HasPrefix(id, "QNEXT:") &&
		(strings.HasSuffix(id, "-SYN") || strings.HasSuffix(id, "-SYN+"))
}

func DerivativesSessionBounds(at time.Time) (time.Time, time.Time) {
	open, _ := RegularSessionBounds(at)
	local := at.In(indiaLocation)
	// Preserve all historical derivative-session regimes.
	minute := marketcalendar.EquityDerivativeCloseMinute(at)
	closeAt := time.Date(local.Year(), local.Month(), local.Day(), 15, minute, 0, 0, indiaLocation)
	return open, closeAt.UTC()
}

func InstrumentSessionBounds(instrumentID string, at time.Time) (time.Time, time.Time) {
	if strings.HasPrefix(strings.ToUpper(instrumentID), "OKX:") {
		start := at.UTC().Truncate(24 * time.Hour)
		return start, start.Add(24 * time.Hour)
	}
	if SyntheticDerivative(instrumentID) {
		return DerivativesSessionBounds(at)
	}
	return RegularSessionBounds(at)
}

func InInstrumentSession(instrumentID string, at time.Time) bool {
	if at.IsZero() {
		return false
	}
	open, closeAt := InstrumentSessionBounds(instrumentID, at)
	return !at.Before(open) && at.Before(closeAt)
}

// BucketForInstrument uses the real trading session for each price authority.
// Weekly, monthly and daily calendar-bucket identity remains unchanged.
func BucketForInstrument(instrumentID string, at time.Time, timeframe string) (time.Time, time.Time, error) {
	if strings.HasPrefix(strings.ToUpper(instrumentID), "OKX:") {
		return cryptoBucketUTC(at, timeframe)
	}
	if !SyntheticDerivative(instrumentID) {
		return Bucket(at, timeframe)
	}
	spec, err := parseTimeframe(timeframe)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if spec.unit != 's' && spec.unit != 'm' && spec.unit != 'h' {
		return Bucket(at, timeframe)
	}
	if !InInstrumentSession(instrumentID, at) {
		return time.Time{}, time.Time{}, ErrOutsideSession
	}
	var duration time.Duration
	switch spec.unit {
	case 's':
		duration = time.Duration(spec.value) * time.Second
	case 'm':
		duration = time.Duration(spec.value) * time.Minute
	case 'h':
		duration = time.Duration(spec.value) * time.Hour
	}
	start, end := InstrumentSessionBounds(instrumentID, at)
	open := start.Add(at.UTC().Sub(start) / duration * duration)
	closeAt := open.Add(duration)
	if closeAt.After(end) {
		closeAt = end
	}
	return open, closeAt, nil
}

type timeframeSpec struct {
	value int
	unit  byte
}

type Engine struct {
	mu             sync.Mutex
	version        string
	bars           map[string]domain.Bar
	pendingVolume  map[string]float64
	utcInstruments map[string]bool
	// Immutable per-instrument provenance for mixed direct adapters.
	instrumentVersions map[string]string
	// Only expiry-day observations are recorded; no per-tick history is stored.
	expirySessions sync.Map
}

func New(version string) *Engine {
	return &Engine{
		version:       version,
		bars:          make(map[string]domain.Bar),
		pendingVolume: make(map[string]float64),
	}
}

// NewWithUTCInstruments uses explicitly certified continuous UTC instruments.
// Copy identities once at startup; all candle/clock/rollup lookups are O(1).
func NewWithUTCInstruments(version string, instruments map[string]bool, versions ...map[string]string) *Engine {
	e := New(version)
	e.utcInstruments = make(map[string]bool, len(instruments))
	for id, enabled := range instruments {
		if enabled {
			e.utcInstruments[id] = true
		}
	}
	if len(versions) > 0 && len(versions[0]) > 0 {
		e.instrumentVersions = make(map[string]string, len(versions[0]))
		for id, value := range versions[0] {
			if e.utcInstruments[id] && value != "" {
				e.instrumentVersions[id] = value
			}
		}
	}
	return e
}

// ObserveSourceExpiry records a known expiry-day source before bucketing.
// Keep the session closed at 15:30 for that date; do not silently splice a
// different expiry into the same synthetic instrument after the cutoff.
func (e *Engine) ObserveSourceExpiry(tick domain.Tick) {
	if e == nil || !SyntheticDerivative(tick.InstrumentID) || tick.SourceExpiry == "" || tick.EventTime.IsZero() {
		return
	}
	day := tick.EventTime.In(indiaLocation).Format("2006-01-02")
	if day >= "2026-12-07" && tick.SourceExpiry == day {
		e.expirySessions.Store(tick.InstrumentID+"|"+day, true)
	}
}

func (e *Engine) expirySession(id string, at time.Time) bool {
	if e == nil || !SyntheticDerivative(id) {
		return false
	}
	_, ok := e.expirySessions.Load(id + "|" + at.In(indiaLocation).Format("2006-01-02"))
	return ok
}

func (e *Engine) InstrumentSessionBounds(id string, at time.Time) (time.Time, time.Time) {
	if e.expirySession(id, at) {
		open, _ := RegularSessionBounds(at)
		local := at.In(indiaLocation)
		closeAt := time.Date(local.Year(), local.Month(), local.Day(), 15, marketcalendar.IndexExpiryCloseMinute(at), 0, 0, indiaLocation)
		return open, closeAt.UTC()
	}
	if e != nil && e.utcInstruments[id] {
		start := at.UTC().Truncate(24 * time.Hour)
		return start, start.Add(24 * time.Hour)
	}
	return InstrumentSessionBounds(id, at)
}

func (e *Engine) InInstrumentSession(id string, at time.Time) bool {
	if at.IsZero() {
		return false
	}
	open, closeAt := e.InstrumentSessionBounds(id, at)
	return !at.Before(open) && at.Before(closeAt)
}

func (e *Engine) BucketForInstrument(id string, at time.Time, timeframe string) (time.Time, time.Time, error) {
	if e.expirySession(id, at) {
		start, end := e.InstrumentSessionBounds(id, at)
		return bucketInSession(at, timeframe, start, end)
	}
	if e != nil && e.utcInstruments[id] {
		return cryptoBucketUTC(at, timeframe)
	}
	return BucketForInstrument(id, at, timeframe)
}

// Preserve non-intraday calendar identities while applying a separately
// configured source-expiry boundary to intraday buckets.
func bucketInSession(at time.Time, timeframe string, start, end time.Time) (time.Time, time.Time, error) {
	spec, err := parseTimeframe(timeframe)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if spec.unit != 's' && spec.unit != 'm' && spec.unit != 'h' {
		return Bucket(at, timeframe)
	}
	if at.Before(start) || !at.Before(end) {
		return time.Time{}, time.Time{}, ErrOutsideSession
	}
	duration, err := ParseTimeframe(timeframe)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	open := start.Add(at.Sub(start) / duration * duration)
	closeAt := open.Add(duration)
	if closeAt.After(end) {
		closeAt = end
	}
	return open, closeAt, nil
}

func SupportedTimeframes() []string {
	return []string{
		"1s", "5s", "10s", "15s", "30s", "45s",
		"1m", "2m", "3m", "5m", "10m", "15m", "30m", "45m",
		"1h", "2h", "3h", "4h",
		"1D", "1W",
		"1M", "3M", "6M", "12M",
	}
}

func ValidateTimeframe(value string) error {
	_, err := parseTimeframe(value)
	return err
}

// ParseTimeframe is retained for callers that need a fixed duration.
// Calendar-based week/month intervals should use Bucket instead.
func ParseTimeframe(value string) (time.Duration, error) {
	spec, err := parseTimeframe(value)
	if err != nil {
		return 0, err
	}
	switch spec.unit {
	case 's':
		return time.Duration(spec.value) * time.Second, nil
	case 'm':
		return time.Duration(spec.value) * time.Minute, nil
	case 'h':
		return time.Duration(spec.value) * time.Hour, nil
	case 'D':
		return 24 * time.Hour, nil
	case 'W':
		return 7 * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("timeframe %q is calendar-based", value)
	}
}

func parseTimeframe(value string) (timeframeSpec, error) {
	value = strings.TrimSpace(value)
	if len(value) < 2 {
		return timeframeSpec{}, fmt.Errorf("unsupported timeframe %q", value)
	}
	unit := value[len(value)-1]
	number := value[:len(value)-1]
	n, err := strconv.Atoi(number)
	if err != nil || n <= 0 {
		return timeframeSpec{}, fmt.Errorf("unsupported timeframe %q", value)
	}

	valid := false
	switch unit {
	case 's':
		valid = n == 1 || n == 5 || n == 10 || n == 15 || n == 30 || n == 45
	case 'm':
		valid = n == 1 || n == 2 || n == 3 || n == 5 || n == 10 || n == 15 || n == 30 || n == 45
	case 'h':
		valid = n >= 1 && n <= 4
	case 'D':
		valid = n == 1
	case 'W':
		valid = n == 1
	case 'M':
		valid = n == 1 || n == 3 || n == 6 || n == 12
	}
	if !valid {
		return timeframeSpec{}, fmt.Errorf("unsupported timeframe %q", value)
	}
	return timeframeSpec{value: n, unit: unit}, nil
}

func Bucket(at time.Time, timeframe string) (time.Time, time.Time, error) {
	spec, err := parseTimeframe(timeframe)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	local := at.In(indiaLocation)
	switch spec.unit {
	case 's', 'm', 'h':
		if !InRegularSession(at) {
			return time.Time{}, time.Time{}, ErrOutsideSession
		}
		var duration time.Duration
		switch spec.unit {
		case 's':
			duration = time.Duration(spec.value) * time.Second
		case 'm':
			duration = time.Duration(spec.value) * time.Minute
		case 'h':
			duration = time.Duration(spec.value) * time.Hour
		}

		sessionOpen, sessionClose := RegularSessionBounds(at)
		elapsed := at.UTC().Sub(sessionOpen)
		open := sessionOpen.Add((elapsed / duration) * duration)
		closeAt := open.Add(duration)
		if closeAt.After(sessionClose) {
			closeAt = sessionClose
		}
		return open, closeAt, nil

	case 'D':
		open := time.Date(
			local.Year(), local.Month(), local.Day(),
			0, 0, 0, 0, indiaLocation,
		)
		return open.UTC(), open.AddDate(0, 0, 1).UTC(), nil

	case 'W':
		dayStart := time.Date(
			local.Year(), local.Month(), local.Day(),
			0, 0, 0, 0, indiaLocation,
		)
		weekday := (int(dayStart.Weekday()) + 6) % 7
		open := dayStart.AddDate(0, 0, -weekday)
		return open.UTC(), open.AddDate(0, 0, 7).UTC(), nil

	case 'M':
		startMonth := ((int(local.Month())-1)/spec.value)*spec.value + 1
		open := time.Date(
			local.Year(), time.Month(startMonth), 1,
			0, 0, 0, 0, indiaLocation,
		)
		return open.UTC(), open.AddDate(0, spec.value, 0).UTC(), nil
	}

	return time.Time{}, time.Time{}, fmt.Errorf("unsupported timeframe %q", timeframe)
}

// Apply returns one forming-bar update for a tick in the current bucket.
// When a tick starts a new bucket, Apply returns the finalized previous bar
// followed by the new forming bar.
func (e *Engine) Apply(tick domain.Tick, timeframe string) ([]domain.Bar, error) {
	if tick.InstrumentID == "" || tick.EventTime.IsZero() {
		return nil, errors.New("tick requires instrument and event time")
	}

	e.ObserveSourceExpiry(tick)
	openTime, closeTime, err := e.BucketForInstrument(tick.InstrumentID, tick.EventTime, timeframe)
	if err != nil {
		return nil, err
	}
	key := tick.InstrumentID + "|" + timeframe

	e.mu.Lock()
	defer e.mu.Unlock()

	version := e.version
	if specific := e.instrumentVersions[tick.InstrumentID]; specific != "" {
		version = specific
	}
	current, exists := e.bars[key]
	if !exists {
		bar := newBar(tick, timeframe, openTime, closeTime, version)
		e.consumePendingVolume(&bar)
		e.bars[key] = bar
		return []domain.Bar{bar}, nil
	}

	if openTime.Before(current.OpenTime) || (current.Final && openTime.Equal(current.OpenTime)) {
		return nil, ErrLateTick
	}

	if openTime.Equal(current.OpenTime) {
		// A clock-generated carry-forward is only a placeholder for an empty
		// active bucket. If genuine market data subsequently arrives inside the
		// bucket, replace the placeholder completely so Open and lineage come
		// from the first real observation rather than the previous close.
		if current.CarryForward && !current.Final {
			observed := newBar(tick, timeframe, openTime, closeTime, version)
			observed.Volume += current.Volume
			e.consumePendingVolume(&observed)
			e.bars[key] = observed
			return []domain.Bar{observed}, nil
		}
		current.High = max(current.High, tick.Price)
		current.Low = min(current.Low, tick.Price)
		current.Close = tick.Price
		current.Volume += tick.Quantity
		current.Quality = worstQuality(current.Quality, tick.Quality)
		current.AuthorityProvider = tick.Provider
		current.SourceSequence = tick.Sequence
		current.SyntheticVersion = tick.SyntheticVersion
		current.SourceExpiry = tick.SourceExpiry
		e.bars[key] = current
		return []domain.Bar{current}, nil
	}

	wasFinal := current.Final
	current.Final = true
	next := newBar(tick, timeframe, openTime, closeTime, version)
	e.consumePendingVolume(&next)
	e.bars[key] = next
	if wasFinal {
		return []domain.Bar{next}, nil
	}
	return []domain.Bar{current, next}, nil
}

// ApplyVolume overlays a traded-volume delta onto a canonical price candle
// without changing its OHLC. If price data for the bucket has not arrived yet,
// the delta is held until the corresponding candle is created.
func (e *Engine) ApplyVolume(tick domain.Tick, timeframe string) ([]domain.Bar, error) {
	if tick.InstrumentID == "" || tick.EventTime.IsZero() {
		return nil, errors.New("volume tick requires instrument and event time")
	}
	if tick.Quantity < 0 {
		return nil, errors.New("volume tick quantity cannot be negative")
	}
	if tick.Quantity == 0 {
		return nil, nil
	}

	openTime, _, err := e.BucketForInstrument(tick.InstrumentID, tick.EventTime, timeframe)
	if err != nil {
		return nil, err
	}
	key := tick.InstrumentID + "|" + timeframe

	e.mu.Lock()
	defer e.mu.Unlock()

	current, exists := e.bars[key]
	if exists {
		if openTime.Before(current.OpenTime) || (current.Final && openTime.Equal(current.OpenTime)) {
			return nil, ErrLateTick
		}
		if openTime.Equal(current.OpenTime) {
			current.Volume += tick.Quantity
			current.VolumeSource = "FUTURES_PROXY"
			current.VolumeStatus = "OBSERVED"
			if tick.Sequence > current.SourceSequence {
				current.SourceSequence = tick.Sequence
			}
			e.bars[key] = current
			return []domain.Bar{current}, nil
		}
	}

	e.pendingVolume[volumeBucketKey(tick.InstrumentID, timeframe, openTime)] += tick.Quantity
	return nil, nil
}

func (e *Engine) consumePendingVolume(bar *domain.Bar) {
	if bar == nil || bar.InstrumentID == "" || bar.OpenTime.IsZero() {
		return
	}
	key := volumeBucketKey(bar.InstrumentID, bar.Timeframe, bar.OpenTime)
	if pending := e.pendingVolume[key]; pending > 0 {
		bar.Volume += pending
		bar.VolumeSource = "FUTURES_PROXY"
		bar.VolumeStatus = "OBSERVED"
		delete(e.pendingVolume, key)
	}
}

func volumeBucketKey(instrumentID, timeframe string, openTime time.Time) string {
	return instrumentID + "|" + timeframe + "|" + strconv.FormatInt(openTime.UnixMilli(), 10)
}

func newBar(tick domain.Tick, timeframe string, openTime, closeTime time.Time, version string) domain.Bar {
	return domain.Bar{
		InstrumentID:        tick.InstrumentID,
		Timeframe:           timeframe,
		OpenTime:            openTime,
		CloseTime:           closeTime,
		Open:                tick.Price,
		High:                tick.Price,
		Low:                 tick.Price,
		Close:               tick.Price,
		Volume:              tick.Quantity,
		Final:               false,
		Revision:            0,
		AuthorityProvider:   tick.Provider,
		Quality:             tick.Quality,
		SourceSequence:      tick.Sequence,
		CandleEngineVersion: version,
		SyntheticVersion:    tick.SyntheticVersion,
		SourceExpiry:        tick.SourceExpiry,
		CreatedAt:           tickCreationTime(tick),
	}
}

func tickCreationTime(tick domain.Tick) time.Time {
	if !tick.ProcessedTime.IsZero() {
		return tick.ProcessedTime.UTC()
	}
	if !tick.ReceivedTime.IsZero() {
		return tick.ReceivedTime.UTC()
	}
	return tick.EventTime.UTC()
}

func worstQuality(a, b domain.Quality) domain.Quality {
	if domain.QualityRank(b) > domain.QualityRank(a) {
		return b
	}
	return a
}

// cryptoBucketUTC is independent of NSE/BSE market sessions. Crypto derivatives
// trade on weekends and across midnight; intraday buckets are UTC anchored.
func cryptoBucketUTC(at time.Time, timeframe string) (time.Time, time.Time, error) {
	spec, err := parseTimeframe(timeframe)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	at = at.UTC()
	switch spec.unit {
	case 's', 'm', 'h':
		var duration time.Duration
		switch spec.unit {
		case 's':
			duration = time.Duration(spec.value) * time.Second
		case 'm':
			duration = time.Duration(spec.value) * time.Minute
		case 'h':
			duration = time.Duration(spec.value) * time.Hour
		}
		start := at.Truncate(duration)
		return start, start.Add(duration), nil
	case 'D':
		start := at.Truncate(24 * time.Hour)
		return start, start.AddDate(0, 0, 1), nil
	case 'W':
		start := at.Truncate(24 * time.Hour)
		start = start.AddDate(0, 0, -(int(start.Weekday())+6)%7)
		return start, start.AddDate(0, 0, 7), nil
	case 'M':
		startMonth := ((int(at.Month())-1)/spec.value)*spec.value + 1
		start := time.Date(at.Year(), time.Month(startMonth), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, spec.value, 0), nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("unsupported crypto timeframe %q", timeframe)
}
