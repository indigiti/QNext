package research

import "testing"

func TestSynPlusSharesProductionOneSidedBookFallback(t *testing.T) {
	price, source, ok := synPlusFairPrice(marketState(100,102,30,0,99))
	if !ok || price != 101 || source != "MID" {
		t.Fatalf("one sided depth must use midpoint: %v %s %v",price,source,ok)
	}
}
