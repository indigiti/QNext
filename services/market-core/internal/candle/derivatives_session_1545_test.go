package candle

import (
	"errors"
	"testing"
	"time"
)

func TestDecemberSyntheticSessionBoundary(t *testing.T) {
	for _, id := range []string{"QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+", "QNEXT:SENSEX-SYN"} {
		at, _ := time.Parse(time.RFC3339, "2026-12-07T15:44:59+05:30")
		open, end, err := BucketForInstrument(id, at, "5s")
		if err != nil || !open.Equal(at.Add(-4*time.Second)) || !end.Equal(at.Add(time.Second)) {
			t.Fatalf("%s: %v %v %v", id, open, end, err)
		}
		if _, _, err := BucketForInstrument(id, at.Add(time.Second), "5s"); !errors.Is(err, ErrOutsideSession) {
			t.Fatalf("%s accepted after segment close: %v", id, err)
		}
		if _, _, err := BucketForInstrument("NSE:NIFTY50", at, "5s"); !errors.Is(err, ErrOutsideSession) {
			t.Fatalf("cash session extended: %v", err)
		}
	}
}
