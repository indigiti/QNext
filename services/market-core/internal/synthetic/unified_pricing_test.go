package synthetic

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestSharedOptionTicksIndependentPricing(t *testing.T) {
	legs := []LegBinding{{"CE", 25000, LegCall}, {"PE", 25000, LegPut}}
	def := Definition{ID:"SYN", Version:"v1", MinimumValidCandidates:1, MaxLegAge:time.Second, MaxLegTimeSkew:time.Second}
	var seq uint64
	next := func() uint64 { seq++; return seq }
	canonical, err := NewAssembler(def, legs, next)
	if err != nil { t.Fatal(err) }
	def.ID = "LTP"
	ltp, err := NewAssemblerWithPricing(def, legs, next, LastTradedLegPrice)
	if err != nil { t.Fatal(err) }
	at := time.Now().UTC()
	call := domain.Tick{InstrumentID:"CE", Price:110, OptionLTP:105, EventTime:at}
	put := domain.Tick{InstrumentID:"PE", Price:90, OptionLTP:95, EventTime:at}
	for _, a := range []*Assembler{canonical,ltp} {
		if _, emitted, err := a.Apply(call); emitted || err != nil { t.Fatalf("first leg: %v %v", emitted,err) }
	}
	c, ok, err := canonical.Apply(put)
	if err != nil || !ok || c.Price != 25020 { t.Fatalf("canonical: %+v %v %v",c,ok,err) }
	l, ok, err := ltp.Apply(put)
	if err != nil || !ok || l.Price != 25010 { t.Fatalf("LTP: %+v %v %v",l,ok,err) }
	put.OptionLTP = 0
	if _, ok, err := ltp.Apply(put); ok || err != nil { t.Fatalf("missing LTP must not emit: %v %v",ok,err) }
	if _, ok, err := canonical.Apply(put); !ok || err != nil { t.Fatalf("canonical unaffected: %v %v",ok,err) }
}
