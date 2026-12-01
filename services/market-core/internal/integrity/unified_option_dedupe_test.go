package integrity

import (
	"testing"
	"time"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestDedupePreservesDistinctOptionLTP(t *testing.T) {
	count := 0
	sink := NewDedupeSink(8,func(domain.Tick) error {count++;return nil})
	tick := domain.Tick{InstrumentID:"CE",Provider:"upstox",EventTime:time.Now(),Price:101,OptionLTP:99,OptionPriceSource:"MID"}
	if err := sink.Handle(tick); err != nil {t.Fatal(err)}
	if err := sink.Handle(tick); err != nil {t.Fatal(err)}
	tick.OptionLTP = 100
	if err := sink.Handle(tick); err != nil {t.Fatal(err)}
	if count != 2 {t.Fatalf("expected two distinct option ticks, got %d",count)}
}
