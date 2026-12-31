package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

var canonicalAuditID = regexp.MustCompile(`^(NSE|BSE|QNEXT|OKX):[A-Za-z0-9_.+\-]{1,100}$`)

type canonicalLaneAudit struct {
	Timeframe    string `json:"timeframe"`
	Expected     int    `json:"expected_regular_buckets"`
	Present      int    `json:"present"`
	Missing      int    `json:"missing"`
	Invalid      int    `json:"invalid"`
	Degraded     int    `json:"degraded_quality"`
	CarryForward int    `json:"carry_forward"`
	Complete     bool   `json:"complete_regular_window"`
}

type canonicalPairAudit struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	Checked    bool   `json:"checked"`
	Compared   int    `json:"compared"`
	Mismatched int    `json:"mismatched"`
	Reason     string `json:"reason,omitempty"`
}

type canonicalDayAudit struct {
	InstrumentID string                      `json:"instrument_id"`
	Day          string                      `json:"utc_day"`
	WindowStart  time.Time                   `json:"window_start"`
	WindowEnd    time.Time                   `json:"window_end"`
	Lanes        []canonicalLaneAudit        `json:"lanes"`
	Pairs        []canonicalPairAudit        `json:"pairs"`
	Derived      []pipeline.HistoricalParity `json:"derived_parity"`
	Scope        string                      `json:"scope"`
}

func canonicalAuditValid(bar domain.Bar) bool {
	return bar.Final && pipeline.ValidHistoricalPrices(bar)
}

// This counts regular-window buckets, not exchange holiday obligations.
// Sparse feeds can legitimately have missing buckets. Never use this
// diagnostic to authorize source retirement or to fabricate missing bars.
func auditCanonicalLane(id, tf string, bars []domain.Bar, start, end time.Time, policy *candle.Engine) canonicalLaneAudit {
	r := canonicalLaneAudit{Timeframe: tf, Present: len(bars)}
	step, err := candle.ParseTimeframe(tf)
	if err != nil || step <= 0 || !end.After(start) || end.Sub(start)%step != 0 {
		r.Invalid = len(bars)
		return r
	}
	r.Expected = int(end.Sub(start) / step)
	seen := make(map[int64]bool, r.Expected)
	for _, b := range bars {
		if b.InstrumentID != id || b.Timeframe != tf || !canonicalAuditValid(b) ||
			b.OpenTime.Before(start) || !b.OpenTime.Before(end) ||
			b.OpenTime.Sub(start)%step != 0 ||
			!b.CloseTime.Equal(b.OpenTime.Add(step)) || seen[b.OpenTime.UnixMilli()] {
			r.Invalid++
			continue
		}
		open, closeAt, err := policy.BucketForInstrument(id, b.OpenTime, tf)
		if err != nil || !open.Equal(b.OpenTime) || !closeAt.Equal(b.CloseTime) {
			r.Invalid++
			continue
		}
		seen[b.OpenTime.UnixMilli()] = true
		if b.Quality != domain.QualityGood && b.Quality != domain.QualityRecovered {
			r.Degraded++
		}
		if b.CarryForward {
			r.CarryForward++
		}
	}
	r.Missing = r.Expected - len(seen)
	r.Complete = r.Expected > 0 && r.Missing == 0 && r.Invalid == 0
	return r
}

// Compare only complete, ordered windows. Compare price and volume values,
// not revisions/digests: matching OHLCV is not proof of identical provenance.
func auditCanonicalPair(source, target []domain.Bar, src, dst canonicalLaneAudit) canonicalPairAudit {
	r := canonicalPairAudit{Source: src.Timeframe, Target: dst.Timeframe}
	if !src.Complete || !dst.Complete || src.Degraded > 0 || dst.Degraded > 0 {
		r.Reason = "incomplete or degraded regular-window data"
		return r
	}
	step, e1 := candle.ParseTimeframe(src.Timeframe)
	width, e2 := candle.ParseTimeframe(dst.Timeframe)
	if e1 != nil || e2 != nil || step <= 0 || width <= step || width%step != 0 {
		r.Reason = "unsupported resolution pair"
		return r
	}
	n := int(width / step)
	if len(target) == 0 || len(source) != len(target)*n {
		r.Reason = "incompatible source and target counts"
		return r
	}
	r.Checked = true
	for i, b := range target {
		children := source[i*n : (i+1)*n]
		hi, lo, vol := children[0].High, children[0].Low, 0.0
		match := children[0].Open == b.Open && children[n-1].Close == b.Close &&
			children[0].OpenTime.Equal(b.OpenTime) && children[n-1].CloseTime.Equal(b.CloseTime)
		for j, child := range children {
			hi = math.Max(hi, child.High)
			lo = math.Min(lo, child.Low)
			vol += child.Volume
			if !child.OpenTime.Equal(b.OpenTime.Add(time.Duration(j)*step)) ||
				child.AuthorityProvider != b.AuthorityProvider ||
				child.SyntheticVersion != b.SyntheticVersion ||
				child.SourceExpiry != b.SourceExpiry ||
				child.VolumeSource != b.VolumeSource {
				match = false
			}
		}
		r.Compared++
		if !match || hi != b.High || lo != b.Low ||
			math.IsNaN(vol) || math.IsInf(vol, 0) ||
			math.Abs(vol-b.Volume) > 1e-9*math.Max(1, math.Max(math.Abs(vol), math.Abs(b.Volume))) {
			r.Mismatched++
		}
	}
	return r
}

func auditCanonicalDay(store *history.Store, id string, day time.Time) (canonicalDayAudit, error) {
	r := canonicalDayAudit{InstrumentID: id, Day: day.Format("2006-01-02"),
		Scope: "regular-window coverage, OHLCV comparison and derived revision parity; no holiday, live-feed, durability or deletion certification"}
	if !canonicalAuditID.MatchString(id) {
		return r, errors.New("unsupported instrument identity")
	}
	policy := candle.New("canonical-day-audit")
	timeframes := []string{"1s", "5s", "1m"}
	lanes := make([][]domain.Bar, len(timeframes))
	for i, tf := range timeframes {
		bars, err := store.LoadDay(id, tf, day)
		if err != nil {
			return r, fmt.Errorf("read %s: %w", tf, err)
		}
		lanes[i] = bars
		for _, b := range bars {
			policy.ObserveSourceExpiry(domain.Tick{InstrumentID: id, EventTime: b.OpenTime, SourceExpiry: b.SourceExpiry})
		}
	}
	r.WindowStart, r.WindowEnd = policy.InstrumentSessionBounds(id, day.Add(12*time.Hour))
	for i, tf := range timeframes {
		r.Lanes = append(r.Lanes, auditCanonicalLane(id, tf, lanes[i], r.WindowStart, r.WindowEnd, policy))
	}
	r.Pairs = []canonicalPairAudit{
		auditCanonicalPair(lanes[0], lanes[1], r.Lanes[0], r.Lanes[1]),
		auditCanonicalPair(lanes[1], lanes[2], r.Lanes[1], r.Lanes[2]),
	}
	return r, nil
}

// auditCanonicalDerivedDay is deliberately opt-in: the normal audit remains
// compatible with operators who only need the three canonical lanes.
func auditCanonicalDerivedDay(store *history.Store, id string, day time.Time) (canonicalDayAudit, error) {
	report, err := auditCanonicalDay(store, id, day)
	if err != nil {
		return report, err
	}
	sources := make(map[string][]domain.Bar, 2)
	for _, tf := range []string{"5s", "1m"} {
		bars, err := store.LoadDay(id, tf, day)
		if err != nil {
			return report, fmt.Errorf("read %s: %w", tf, err)
		}
		sources[tf] = bars
	}
	for _, tf := range []string{"10s", "15s", "30s", "45s", "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h"} {
		source, _ := pipeline.HistoricalSourceTimeframe(tf)
		existing, err := store.LoadDay(id, tf, day)
		if err != nil {
			return report, fmt.Errorf("read %s: %w", tf, err)
		}
		parity, err := pipeline.AuditHistoricalIntraday(id, tf, sources[source], existing, candle.New("canonical-derived-audit"))
		if err != nil {
			return report, fmt.Errorf("audit %s: %w", tf, err)
		}
		report.Derived = append(report.Derived, parity)
	}
	return report, nil
}

func canonicalAuditCLI(args []string, out io.Writer) error {
	if len(args) != 3 && (len(args) != 4 || args[3] != "--derived") {
		return errors.New("usage: --audit-canonical-day STORAGE_ROOT INSTRUMENT_ID UTC_DAY [--derived]")
	}
	root := args[0]
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		return errors.New("absolute storage root required")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return errors.New("storage root unavailable")
	}
	day, err := time.Parse("2006-01-02", args[2])
	if err != nil || !day.Before(time.Now().UTC().Truncate(24*time.Hour)) {
		return errors.New("closed UTC day required")
	}
	audit := auditCanonicalDay
	if len(args) == 4 {
		audit = auditCanonicalDerivedDay
	}
	r, err := audit(history.New(root), args[1], day)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(r)
}
