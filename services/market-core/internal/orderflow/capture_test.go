package orderflow

import (
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestRecentCapturedOnly(t *testing.T) {
	var r Recent
	a := domain.Tick{Provider: "okx", InstrumentID: "OKX:TEST", TradeID: "a", Price: 100, Quantity: 2, AggressorSide: "BUY", TradeTime: time.UnixMilli(10000), Quality: domain.QualityGood}
	r.Observe(a)
	r.Observe(a)
	a.TradeID = "b"
	a.AggressorSide = "SELL"
	a.Quantity = 3
	r.Observe(a)
	a.TradeID = "c"
	a.AggressorSide = "UNKNOWN"
	a.Quantity = 4
	r.Observe(a)
	a.TradeID = ""
	r.Observe(a)
	a.TradeID = "synthetic"
	a.SyntheticVersion = "SYN"
	r.Observe(a)
	out := r.Read("OKX:TEST", 5000, 20000, 5000)
	if out.Coverage != "CAPTURED_PARTIAL" || len(out.Bars) != 1 || len(out.Bars[0].Rows) != 1 {
		t.Fatalf("invalid snapshot: %+v", out)
	}
	row := out.Bars[0].Rows[0]
	if row.Buy != 2 || row.Sell != 3 || row.Unknown != 4 {
		t.Fatalf("invalid quantities: %+v", row)
	}
	if len(r.Read("OTHER", 5000, 20000, 5000).Bars) != 0 {
		t.Fatal("cross-instrument data leak")
	}
}
