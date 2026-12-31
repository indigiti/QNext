package dhan

import "testing"

func TestKeyRegistryAdmissionAtCapacity(t *testing.T) {
	r := NewKeyRegistry(nil)
	for i := 1; i <= 1000; i++ {
		r.Ensure(InstrumentKey{ExchangeSegment: "NSE_FNO", SecurityID: int64(i), Instrument: "OPTIDX"})
	}
	first := InstrumentKey{ExchangeSegment: "NSE_FNO", SecurityID: 1, Instrument: "OPTIDX"}
	next := InstrumentKey{ExchangeSegment: "NSE_FNO", SecurityID: 1001, Instrument: "OPTIDX"}
	r.Ensure(first, next)
	if !r.Contains(first) || r.Contains(next) || len(r.Snapshot()) != 1000 {
		t.Fatal("capacity must preserve existing keys and reject new ones")
	}
	r.RemoveDynamic(first)
	r.Ensure(next)
	if r.Contains(first) || !r.Contains(next) || len(r.Snapshot()) != 1000 {
		t.Fatal("retired capacity must admit a new key")
	}
}
