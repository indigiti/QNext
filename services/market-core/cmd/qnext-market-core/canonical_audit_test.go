package main

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

func canonicalFixture(id, tf string, start time.Time, step time.Duration, n int) []domain.Bar {
	bars := make([]domain.Bar, n)
	for i := range bars {
		at := start.Add(time.Duration(i) * step)
		bars[i] = domain.Bar{InstrumentID: id, Timeframe: tf, OpenTime: at,
			CloseTime: at.Add(step), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: step.Seconds(), Final: true, Quality: domain.QualityGood,
			AuthorityProvider: "fixture"}
	}
	return bars
}

func TestCanonicalAuditCoverageAndParity(t *testing.T) {
	id := "NSE:NIFTY50"
	policy := candle.New("fixture")
	start, end := policy.InstrumentSessionBounds(id, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	one := canonicalFixture(id, "1s", start, time.Second, int(end.Sub(start)/time.Second))
	five := canonicalFixture(id, "5s", start, 5*time.Second, int(end.Sub(start)/(5*time.Second)))
	minute := canonicalFixture(id, "1m", start, time.Minute, int(end.Sub(start)/time.Minute))
	a := auditCanonicalLane(id, "1s", one, start, end, policy)
	b := auditCanonicalLane(id, "5s", five, start, end, policy)
	c := auditCanonicalLane(id, "1m", minute, start, end, policy)
	if !a.Complete || !b.Complete || !c.Complete || a.Expected != 22500 || b.Expected != 4500 || c.Expected != 375 {
		t.Fatalf("bad coverage: %+v %+v %+v", a, b, c)
	}
	for _, p := range []canonicalPairAudit{auditCanonicalPair(one, five, a, b), auditCanonicalPair(five, minute, b, c)} {
		if !p.Checked || p.Mismatched != 0 || p.Compared == 0 {
			t.Fatalf("bad parity: %+v", p)
		}
	}
	five[0].Volume++
	p := auditCanonicalPair(one, five, a, b)
	if !p.Checked || p.Mismatched != 1 {
		t.Fatalf("volume mismatch not detected: %+v", p)
	}
	partial := one[1:]
	a = auditCanonicalLane(id, "1s", partial, start, end, policy)
	if a.Complete || a.Missing != 1 || auditCanonicalPair(partial, five, a, b).Checked {
		t.Fatalf("incomplete source accepted: %+v", a)
	}
}

func TestCanonicalAuditRejectsMalformedAndDuplicate(t *testing.T) {
	id := "NSE:NIFTY50"
	policy := candle.New("fixture")
	start, end := policy.InstrumentSessionBounds(id, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	bars := canonicalFixture(id, "1m", start, time.Minute, 375)
	bars[0].Final = false
	bars[2] = bars[1]
	r := auditCanonicalLane(id, "1m", bars, start, end, policy)
	if r.Complete || r.Invalid != 2 || r.Missing != 2 {
		t.Fatalf("invalid lane accepted: %+v", r)
	}
}

func TestCanonicalAuditEmptyHistoryAndContinuousWindow(t *testing.T) {
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	r, err := auditCanonicalDay(history.New(t.TempDir()), "OKX:XAU-USDT-SWAP", day)
	if err != nil || len(r.Lanes) != 3 || len(r.Pairs) != 2 {
		t.Fatalf("bad report: %+v %v", r, err)
	}
	for i, n := range []int{86400, 17280, 1440} {
		if r.Lanes[i].Expected != n || r.Lanes[i].Missing != n || r.Lanes[i].Complete {
			t.Fatalf("empty continuous lane accepted: %+v", r.Lanes[i])
		}
	}
	if r.Pairs[0].Checked || r.Pairs[1].Checked {
		t.Fatal("empty inputs compared")
	}
}

func TestCanonicalDerivedAuditEmptyHistoryNeverCertifies(t *testing.T) {
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	report, err := auditCanonicalDerivedDay(history.New(t.TempDir()), "NSE:NIFTY50", day)
	if err != nil || len(report.Derived) != 15 {
		t.Fatalf("derived audit: %+v %v", report, err)
	}
	for _, row := range report.Derived {
		if row.Parity || row.MatchedBars != 0 || row.SourceTimeframe == "" {
			t.Fatalf("empty lane incorrectly certified: %+v", row)
		}
	}
}

type derivedDayAudit struct {
	canonicalDayAudit
	Derived []pipeline.HistoricalParity `json:"derived_parity"`
}

func auditCanonicalDerivedDay(store *history.Store, id string, day time.Time) (derivedDayAudit, error) {
	canonical, err := auditCanonicalDay(store, id, day)
	report := derivedDayAudit{canonicalDayAudit: canonical}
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

func TestOperatorDerivedDayAudit(t *testing.T) {
	root := os.Getenv("QNEXT_AUDIT_ROOT")
	if root == "" {
		t.Skip("operator audit not requested")
	}
	id := os.Getenv("QNEXT_AUDIT_INSTRUMENT")
	day, err := time.Parse("2006-01-02", os.Getenv("QNEXT_AUDIT_DAY"))
	if err != nil || !day.Before(time.Now().UTC().Truncate(24*time.Hour)) {
		t.Fatal("closed UTC day required")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		t.Fatal("storage root unavailable")
	}
	report, err := auditCanonicalDerivedDay(history.New(root), id, day)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(data))
}
