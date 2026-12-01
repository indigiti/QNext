package orderflow

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestProfileProvenanceAndVolume(t *testing.T) {
	from := time.Unix(100, 0)
	to := from.Add(time.Minute)
	trade := func(id, side string, price, qty float64) domain.Tick {
		return domain.Tick{InstrumentID: "FUT", Provider: "okx", TradeID: id, AggressorSide: side, Price: price, Quantity: qty, TradeTime: from, Quality: domain.QualityGood}
	}
	a := trade("a", "BUY", 100, 5)
	b := trade("b", "SELL", 100, 3)
	c := trade("c", "UNKNOWN", 101, 2)
	out, err := BuildProfile([]domain.Tick{a, b, c, a}, "FUT", "okx", from, to, 1, 0.7)
	if err != nil || out.Total != 10 || out.KnownDelta != 2 || out.Unknown != 2 || out.POC != 100 || out.VAH != 100 || out.VAL != 100 {
		t.Fatalf("unexpected profile %+v: %v", out, err)
	}
	a.Quantity++
	if _, err := BuildProfile([]domain.Tick{a, trade("a", "BUY", 100, 5)}, "FUT", "okx", from, to, 1, 0.7); err == nil {
		t.Fatal("conflicting duplicate accepted")
	}
	a.TradeID = ""
	if _, err := BuildProfile([]domain.Tick{a}, "FUT", "okx", from, to, 1, 0.7); err == nil {
		t.Fatal("unidentified update accepted")
	}
	a.TradeID = "a"
	a.SyntheticVersion = "SYN"
	if _, err := BuildProfile([]domain.Tick{a}, "FUT", "okx", from, to, 1, 0.7); err == nil {
		t.Fatal("synthetic execution accepted")
	}
}
