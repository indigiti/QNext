package stream

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/volumeledger"
)

// ErrCanonicalRecoveryPreflight identifies a failure before any canonical
// history writes or publication. Auto activation may retain the legacy path.
var ErrCanonicalRecoveryPreflight = errors.New("SYN+ canonical recovery preflight failed")

func recoveryPreflight(err error) error {
	return fmt.Errorf("%w: %v", ErrCanonicalRecoveryPreflight, err)
}

// RecoverCanonicalSynPlus reconstructs the current trading day's intraday
// pipeline before the live collector starts. The source journal is the same
// one-second snapshot authority used in live mode. No provider backfill or
// synthetic carry is invented. Existing finalized OHLC is never overwritten.
func (h *WebSocketHandler) RecoverCanonicalSynPlus(root, id string, store *history.Store, through time.Time) error {
	b := h.shadows[strings.ToUpper(strings.TrimSpace(id))]
	if b == nil || store == nil || through.IsZero() {
		return errors.New("canonical SYN+ recovery requires configured market, history and cutoff")
	}
	day := through.UTC().Truncate(24 * time.Hour)
	entries, err := volumeledger.New(root).Read(b.volumeSourceID, day, through.Add(time.Millisecond))
	if err != nil {
		return recoveryPreflight(err)
	}
	b.volumeMu.Lock()
	defer b.volumeMu.Unlock()
	if b.canonical == nil || !b.lastPriceAt.IsZero() {
		return errors.New("SYN+ recovery must precede live publication")
	}
	// Replay into private candidate state. Incompatible legacy history must
	// not mutate the active bridge or race its session-close clock.
	version := ""
	if os.Getenv("QNEXT_SYN_PLUS_RECOVERY_CHECKPOINT") == "1" {
		version = checkpointVersion()
	}
	price, err := recoverPriceReplay(root, b.instrumentID, b.timeframes, through, b.sequence.Load(), version)
	if err != nil {
		return recoveryPreflight(err)
	}
	engine, canonical, replayed := price.engine, price.canonical, price.replayed
	lastPriceAt, sequence, snapshotCount := price.lastPrice, price.sequence, price.count
	var lastClose time.Time
	remember := func(bars []domain.Bar) { rememberPriceBars(replayed, bars) }
	if !lastPriceAt.IsZero() {
		_, end := engine.InstrumentSessionBounds(b.instrumentID, lastPriceAt)
		cutoff := end
		if price.tickMode && through.Before(end) {
			cutoff = through.UTC().Add(-500 * time.Millisecond).Truncate(time.Second)
		}
		if price.tickMode || !through.Before(end) {
			bars, err := canonical.AdvanceClock(cutoff, func(string, domain.Tick, time.Time) bool { return false })
			if err != nil {
				return recoveryPreflight(err)
			}
			remember(bars)
			if !cutoff.Before(end) {
				lastClose = end
			}
		}
	}
	// Check all existing intraday finals before performing any writes. A
	// missing/corrupt journal or prior incompatible candle authority is a
	// migration blocker, not a reason to silently replace historical prices.
	// Existing bars already live in replayed; retain only membership here.
	persisted := make(map[string]struct{})
	for _, tf := range b.timeframes {
		duration, err := candle.ParseTimeframe(tf)
		if err != nil || duration > 24*time.Hour {
			continue
		}
		existing, err := store.LoadDay(b.instrumentID, tf, day)
		if err != nil {
			return recoveryPreflight(err)
		}
		for _, old := range existing {
			next, ok := replayed[old.Key()]
			if !ok || !next.Final || !sameRecoveredPrice(old, next) {
				return recoveryPreflight(fmt.Errorf("SYN+ restart history conflict: %s %s", tf, old.OpenTime.Format(time.RFC3339)))
			}
			// Preserve the original provenance and correction revision.
			replayed[old.Key()] = old
			persisted[old.Key()] = struct{}{}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].EventTimeMS < entries[j].EventTimeMS })
	prefix := make([]float64, len(entries)+1)
	for i, entry := range entries {
		prefix[i+1] = prefix[i] + entry.Quantity
		if math.IsInf(prefix[i+1], 0) || math.IsNaN(prefix[i+1]) {
			return recoveryPreflight(errors.New("futures volume recovery total is not finite"))
		}
	}
	volume := func(from, to time.Time) (float64, bool) {
		i := sort.Search(len(entries), func(i int) bool { return entries[i].EventTimeMS >= from.UnixMilli() })
		j := sort.Search(len(entries), func(i int) bool { return entries[i].EventTimeMS >= to.UnixMilli() })
		if j <= i {
			return 0, false
		}
		return prefix[j] - prefix[i], true
	}
	bars := make([]domain.Bar, 0, len(replayed))
	for _, bar := range replayed {
		bars = append(bars, bar)
	}
	// Durably restore canonical children before any dependent target. The
	// omission writer can then prove a reconstructed target, or retain it
	// physically if corrections or incomplete lineage prevent exact parity.
	sort.Slice(bars, func(i, j int) bool {
		a, b := recoveryLaneOrder(bars[i].Timeframe), recoveryLaneOrder(bars[j].Timeframe)
		if a != b {
			return a < b
		}
		if bars[i].Timeframe != bars[j].Timeframe {
			return bars[i].Timeframe < bars[j].Timeframe
		}
		return bars[i].OpenTime.Before(bars[j].OpenTime)
	})
	// Each lane is chronological. Batch only records in the same UTC
	// partition; recovery must remain durable before the bridge is installed.
	pending := make([]domain.Bar, 0, history.MaxRecoveryBatch)
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		if err := store.AppendRecoveryBatch(pending); err != nil {
			return err
		}
		pending = pending[:0]
		return nil
	}
	for i, bar := range bars {
		_, exists := persisted[bar.Key()]
		old := bar // persisted provenance was substituted during preflight
		closeAt := bar.CloseTime
		_, sessionEnd := engine.InstrumentSessionBounds(b.instrumentID, bar.OpenTime)
		if closeAt.After(sessionEnd) {
			closeAt = sessionEnd
		}
		if q, found := volume(bar.OpenTime, closeAt); found && q > bar.Volume {
			bar.Volume = q
			bar.VolumeSource, bar.VolumeStatus = "FUTURES_PROXY", "OBSERVED"
		}
		if bar.Final && (!exists || bar.Volume > old.Volume) {
			bar.Recovered = true
			if exists {
				bar.Revision = old.Revision + 1
				bar.Corrected = true
				bar.CorrectedAt = through.UTC()
			}
			// Recovery is off the live tick path; make recovered finals durable
			// before publishing the latest state or subscribing to the feed.
			if len(pending) > 0 {
				first := pending[0]
				if len(pending) == history.MaxRecoveryBatch || first.Timeframe != bar.Timeframe ||
					!first.OpenTime.UTC().Truncate(24*time.Hour).Equal(bar.OpenTime.UTC().Truncate(24*time.Hour)) {
					if err := flush(); err != nil {
						return err
					}
				}
			}
			pending = append(pending, bar)
		}
		bars[i] = bar
	}
	if err := flush(); err != nil {
		return err
	}
	if len(price.checkpoint) > 0 {
		if err := savePriceCheckpoint(checkpointPath(root, b.instrumentID), price.checkpoint); err != nil {
			log.Printf("SYN+ recovery checkpoint not saved: %v", err)
		}
	}
	// All validation and required writes succeeded. Install the candidate
	// while holding volumeMu; no forming bar was published during preflight.
	b.engine = engine
	b.canonical = canonical
	b.sequence.Store(sequence)
	b.lastPriceAt = lastPriceAt
	b.lastClose = lastClose
	for _, bar := range bars {
		b.rememberBar(bar)
	}
	// Seed only recent bucket totals for future live deltas. Start from the
	// full journal total, not from zero, to avoid restart volume regression.
	for tf, recent := range b.recentBars {
		for _, bar := range recent {
			end := bar.CloseTime
			_, sessionEnd := engine.InstrumentSessionBounds(b.instrumentID, bar.OpenTime)
			if end.After(sessionEnd) {
				end = sessionEnd
			}
			if q, found := volume(bar.OpenTime, end); found {
				b.volumeDirect[tf] = append(b.volumeDirect[tf], synPlusVolumeMirror{openTime: bar.OpenTime, volume: q})
			}
			if bar.Volume > 0 {
				b.rememberVolume(bar)
			}
		}
		if len(recent) != 0 {
			b.broker.PublishBar(recent[len(recent)-1])
		}
	}
	b.recoveryAt = through.UTC()
	b.recoveryWatermark = b.lastPriceAt
	b.recoverySnapshots = snapshotCount
	return nil
}

func sameRecoveredPrice(a, b domain.Bar) bool {
	return a.OpenTime.Equal(b.OpenTime) && a.CloseTime.Equal(b.CloseTime) &&
		a.Open == b.Open && a.High == b.High && a.Low == b.Low && a.Close == b.Close &&
		(a.SourceExpiry == "" || a.SourceExpiry == b.SourceExpiry) &&
		(a.SyntheticVersion == "" || a.SyntheticVersion == b.SyntheticVersion)
}

// ActivateCanonicalSynPlus is called before provider subscriptions start.
// Auto mode retains the existing chart path only on a pre-write recovery
// conflict. Strict mode rejects any failure. Neither mode switches a live
// pipeline or falls back after a potentially partial history write.
func (h *WebSocketHandler) ActivateCanonicalSynPlus(root, id string, timeframes []string, store *history.Store, through time.Time, strict bool) (bool, error) {
	b := h.shadows[strings.ToUpper(strings.TrimSpace(id))]
	if b == nil || store == nil {
		return false, errors.New("canonical SYN+ market or history unavailable")
	}
	b.volumeMu.Lock()
	legacyFrames := append([]string(nil), b.timeframes...)
	b.volumeMu.Unlock()
	if err := h.EnableCanonicalSynPlus(id, timeframes, store); err != nil {
		return false, err
	}
	if err := h.RecoverCanonicalSynPlus(root, id, store, through); err != nil {
		if strict || !errors.Is(err, ErrCanonicalRecoveryPreflight) {
			return false, err
		}
		b.volumeMu.Lock()
		defer b.volumeMu.Unlock()
		if !b.lastPriceAt.IsZero() || !b.recoveryAt.IsZero() {
			return false, err
		}
		b.canonical = nil
		b.history = nil
		b.timeframes = legacyFrames
		b.activationBlocker = err.Error()
		return false, nil
	}
	return true, nil
}

func recoveryLaneOrder(tf string) int {
	switch tf {
	case "1s":
		return 0
	case "5s":
		return 1
	case "1m":
		return 2
	default:
		return 3
	}
}
