package synthetic

import (
	"fmt"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

// Uses only the existing public API, so this identical workload can run on
// the pre-OPT baseline as well as the candidate.
func BenchmarkOptAssemblerLiveTick(b *testing.B) {
	at := time.Unix(1700000000, 0).UTC()
	var legs []LegBinding
	var ticks []domain.Tick
	for i := 0; i < 15; i++ {
		strike := float64(24000 + 50*i)
		for _, side := range []LegSide{LegCall, LegPut} {
			id := fmt.Sprintf("%d-%s", i, side)
			legs = append(legs, LegBinding{InstrumentID: id, Strike: strike, Side: side})
			ticks = append(ticks, domain.Tick{InstrumentID: id, Price: 100, EventTime: at, ReceivedTime: at, ProcessedTime: at, Quality: domain.QualityGood})
		}
	}
	var seq uint64
	assembler, err := NewAssembler(Definition{ID: "SYN", Version: "test", MinimumValidCandidates: 3, MaxLegAge: time.Second, MaxLegTimeSkew: time.Second}, legs, func() uint64 {
		seq++
		return seq
	})
	if err != nil {
		b.Fatal(err)
	}
	for _, tick := range ticks {
		if _, _, err := assembler.Apply(tick); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick := ticks[i%len(ticks)]
		tick.Price = 100 + float64(i%10)
		if _, emitted, err := assembler.Apply(tick); err != nil || !emitted {
			b.Fatalf("unexpected result emitted=%v err=%v", emitted, err)
		}
	}
}
