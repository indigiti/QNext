package research

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/provider/upstox"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
	"github.com/indigiti/QNext/services/market-core/internal/synthetic"
)

type sharedTestDecoder struct {
	envelope upstox.DecodedEnvelope
	calls    int
}

func (d *sharedTestDecoder) Decode([]byte) (upstox.DecodedEnvelope, error) {
	d.calls++
	return d.envelope, nil
}

func sharedTestNormalizer(t *testing.T) *upstox.Normalizer {
	t.Helper()
	registry := symbol.NewRegistry()
	for _, id := range []string{"p-CE", "p-PE"} {
		if err := registry.Register(symbol.Instrument{
			ID: id, Symbol: id, Name: id, AssetClass: "OPTION",
			Exchange: "NSE", Currency: "INR", Timezone: "Asia/Kolkata",
		}); err != nil {
			t.Fatal(err)
		}
		if err := registry.RegisterProvider(symbol.ProviderInstrument{
			Provider: upstox.ProviderName, InstrumentID: id, ProviderKey: id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	normalizer, err := upstox.NewNormalizer(registry)
	if err != nil {
		t.Fatal(err)
	}
	return normalizer
}

func TestSharedFramePreservesBothLegacyCalculations(t *testing.T) {
	root := t.TempDir()
	collector, err := NewSynPlusCollector(root, SynPlusConfig{
		InstrumentID: "QNEXT:NIFTY-SYN+", Version: "legacy-plus",
		MinimumValidCandidates: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()

	var seq uint64
	next := func() uint64 { seq++; return seq }
	assembler, err := synthetic.NewAssembler(synthetic.Definition{
		ID: "QNEXT:NIFTY-SYN", Version: "legacy-syn", MinimumValidCandidates: 1,
		MaxLegAge: 2 * time.Second, MaxLegTimeSkew: time.Second,
	}, []synthetic.LegBinding{
		{InstrumentID: "p-CE", Strike: 25000, Side: synthetic.LegCall},
		{InstrumentID: "p-PE", Strike: 25000, Side: synthetic.LegPut},
	}, next)
	if err != nil {
		t.Fatal(err)
	}

	plan := testPlan()
	addContractPair(&plan, "p", 25000, plan.CurrentExpiry)
	// Research-only next expiry is deliberately absent from the production registry.
	addContractPair(&plan, "next", 25000, plan.NextExpiry)
	decoder := &sharedTestDecoder{}
	var syn domain.Tick
	p := &SharedFrameProcessor{
		Decoder: decoder, Normalizer: sharedTestNormalizer(t), NextSequence: next,
		ProductionKey: func(key string) bool { return key == "p-CE" || key == "p-PE" },
		OnTick: func(tick domain.Tick) error {
			out, ok, err := assembler.Apply(tick)
			if ok {
				syn = out
			}
			return err
		},
		Research: NewResearchStateHub(collector),
	}
	at := time.Date(2026, 9, 28, 4, 0, 0, 200000000, time.UTC)
	for i := 0; i < 2; i++ {
		ts := at.Add(time.Duration(i) * time.Second)
		decoder.envelope = testEnvelope(ts, 25000, 110, 100)
		// The legacy pricing policies intentionally differ for one-sided depth.
		// Production uses the midpoint 110; SYN+ uses the microprice 111.
		call := marketState(109, 111, 30, 0, 110)
		put := microState(100)
		decoder.envelope.Feeds["p-CE"] = upstox.Feed{LTPC: call.LTPC, FullFeed: &call}
		decoder.envelope.Feeds["p-PE"] = upstox.Feed{LTPC: put.LTPC, FullFeed: &put}
		decoder.envelope.Feeds["next-CE"] = upstox.Feed{LTPC: &upstox.LTPC{LTP: 999}}
		result, err := p.Process(nil, ts.Add(time.Millisecond), plan)
		if err != nil || result.ProductionError != nil || result.ResearchError != nil || result.ProductionTicks != 2 {
			t.Fatalf("shared frame: %+v %v", result, err)
		}
		if syn.Price != 25010 || syn.SyntheticVersion != "legacy-syn" {
			t.Fatalf("production changed: %+v", syn)
		}
	}
	if decoder.calls != 2 {
		t.Fatalf("expected one decode per frame, got %d", decoder.calls)
	}
	data, err := os.ReadFile(filepath.Join(root, "research", "synthetic", "1s", "2026", "09", "2026-09-28.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var snapshot SynPlusSnapshot
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Value != 25011 || snapshot.Version != "legacy-plus" || snapshot.ValidCandidates != 1 {
		t.Fatalf("research changed: %+v", snapshot)
	}
}

type sharedFailingResearch struct{ calls int }

func (s *sharedFailingResearch) Observe(upstox.DecodedEnvelope, upstox.ResearchPlan) error {
	s.calls++
	return errors.New("research failure")
}

func TestSharedFrameKeepsResearchErrorSeparate(t *testing.T) {
	decoder := &sharedTestDecoder{envelope: upstox.DecodedEnvelope{CurrentTS: "1790823600000"}}
	research := &sharedFailingResearch{}
	p := &SharedFrameProcessor{
		Decoder:       decoder,
		Normalizer:    sharedTestNormalizer(t),
		NextSequence:  func() uint64 { return 1 },
		ProductionKey: func(string) bool { return true },
		OnTick:        func(domain.Tick) error { return nil },
		Research:      research,
	}
	result, err := p.Process(nil, time.UnixMilli(1790823600001), upstox.ResearchPlan{})
	if err != nil || result.ProductionError != nil || result.ResearchError == nil || research.calls != 1 {
		t.Fatalf("failure isolation: %+v %v", result, err)
	}
}
