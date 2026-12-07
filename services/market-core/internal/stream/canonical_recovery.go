package stream

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/research"
	"github.com/indigiti/QNext/services/market-core/internal/volumeledger"
)

// RecoverCanonicalSynPlus reconstructs the current trading day's intraday
// pipeline before the live collector starts. The source journal is the same
// one-second snapshot authority used in live mode. No provider backfill or
// synthetic carry is invented. Existing finalized OHLC is never overwritten.
func (h *WebSocketHandler) RecoverCanonicalSynPlus(root, id string, store *history.Store, through time.Time) error {
	b := h.shadows[strings.ToUpper(strings.TrimSpace(id))]
	if b == nil || store == nil || through.IsZero() {
		return errors.New("canonical SYN+ recovery requires configured market, history and cutoff")
	}
	snapshots, err := research.ReadSynPlusDay(root, b.instrumentID, through)
	if err != nil {
		return err
	}
	day := through.UTC().Truncate(24 * time.Hour)
	entries, err := volumeledger.New(root).Read(b.volumeSourceID, day, through.Add(time.Millisecond))
	if err != nil {
		return err
	}
	b.volumeMu.Lock()
	defer b.volumeMu.Unlock()
	if b.canonical == nil || !b.lastPriceAt.IsZero() {
		return errors.New("SYN+ recovery must precede live publication")
	}
	replayed := make(map[string]domain.Bar)
	remember := func(bars []domain.Bar) {
		for _, bar := range bars {
			duration, err := candle.ParseTimeframe(bar.Timeframe)
			if err == nil && duration <= 24*time.Hour {
				replayed[bar.Key()] = bar
			}
		}
	}
	for _, snapshot := range snapshots {
		at := time.UnixMilli(snapshot.SnapshotAtMS).UTC()
		tick := domain.Tick{
			InstrumentID: b.instrumentID, Provider: "qnext-syn-plus-shadow",
			Price: snapshot.Value, EventTime: at, ReceivedTime: at,
			Sequence: b.sequence.Add(1), Quality: domain.QualityGood,
			SyntheticVersion: snapshot.Version, SourceExpiry: snapshot.Expiry,
		}
		b.engine.ObserveSourceExpiry(tick)
		if !b.engine.InInstrumentSession(b.instrumentID, at) {
			continue
		}
		bars, err := b.canonical.ApplyTick(tick)
		if err != nil {
			return err
		}
		remember(bars)
		b.lastPriceAt = at
	}
	if !b.lastPriceAt.IsZero() {
		_, end := b.engine.InstrumentSessionBounds(b.instrumentID, b.lastPriceAt)
		if !through.Before(end) {
			bars, err := b.canonical.AdvanceClock(end, func(string, domain.Tick, time.Time) bool { return false })
			if err != nil {
				return err
			}
			remember(bars)
			b.lastClose = end
		}
	}
	// Check all existing intraday finals before performing any writes. A
	// missing/corrupt journal or prior incompatible candle authority is a
	// migration blocker, not a reason to silently replace historical prices.
	for _, tf := range b.timeframes {
		duration, err := candle.ParseTimeframe(tf)
		if err != nil || duration > 24*time.Hour {
			continue
		}
		existing, err := store.LoadDay(b.instrumentID, tf, day)
		if err != nil {
			return err
		}
		for _, old := range existing {
			next, ok := replayed[old.Key()]
			if !ok || !next.Final || !sameRecoveredPrice(old, next) {
				return fmt.Errorf("SYN+ restart history conflict: %s %s", tf, old.OpenTime.Format(time.RFC3339))
			}
			// Preserve the original provenance and correction revision.
			replayed[old.Key()] = old
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].EventTimeMS < entries[j].EventTimeMS })
	prefix := make([]float64, len(entries)+1)
	for i, entry := range entries {
		prefix[i+1] = prefix[i] + entry.Quantity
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
	sort.Slice(bars, func(i, j int) bool {
		if bars[i].OpenTime.Equal(bars[j].OpenTime) {
			return bars[i].Timeframe < bars[j].Timeframe
		}
		return bars[i].OpenTime.Before(bars[j].OpenTime)
	})
	// Identify persisted finals independently from their historical metadata.
	persisted := make(map[string]domain.Bar)
	for _, tf := range b.timeframes {
		duration, err := candle.ParseTimeframe(tf)
		if err != nil || duration > 24*time.Hour {
			continue
		}
		existing, err := store.LoadDay(b.instrumentID, tf, day)
		if err != nil {
			return err
		}
		for _, old := range existing {
			persisted[old.Key()] = old
		}
	}
	for _, bar := range bars {
		old, exists := persisted[bar.Key()]
		closeAt := bar.CloseTime
		_, sessionEnd := b.engine.InstrumentSessionBounds(b.instrumentID, bar.OpenTime)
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
			if err := store.AppendBar(bar); err != nil {
				return err
			}
		}
		b.rememberBar(bar)
	}
	// Seed only recent bucket totals for future live deltas. Start from the
	// full journal total, not from zero, to avoid restart volume regression.
	for tf, recent := range b.recentBars {
		for _, bar := range recent {
			end := bar.CloseTime
			_, sessionEnd := b.engine.InstrumentSessionBounds(b.instrumentID, bar.OpenTime)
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
	b.recoverySnapshots = len(snapshots)
	return nil
}

func sameRecoveredPrice(a, b domain.Bar) bool {
	return a.OpenTime.Equal(b.OpenTime) && a.CloseTime.Equal(b.CloseTime) &&
		a.Open == b.Open && a.High == b.High && a.Low == b.Low && a.Close == b.Close &&
		(a.SourceExpiry == "" || a.SourceExpiry == b.SourceExpiry)
}
