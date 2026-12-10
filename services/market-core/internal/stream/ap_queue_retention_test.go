package stream

import (
	"testing"
	"time"
)

func TestAPSubscriberEvictionClearsRetainedPayloads(t *testing.T) {
	s := newSubscriberState(2)
	base := time.Unix(1700000000, 0)
	for i := 0; i < 2; i++ {
		event := BarEvent{Seq: uint64(i + 1), StreamID: "test", Bar: bar("NSE:NIFTY50", "5s", base.Add(time.Duration(i)*5*time.Second), 100)}
		s.enqueue(event)
	}
	final := BarEvent{Seq: 3, StreamID: "test", Bar: bar("NSE:NIFTY50", "5s", base, 101)}
	final.Bar.Final = true
	result := s.enqueue(final)
	if result.droppedForming != 1 || result.overflow || len(s.queue) != 2 {
		t.Fatalf("unexpected enqueue outcome: %+v", result)
	}
	if s.queue[0].Seq != 2 || s.queue[1].Seq != 3 {
		t.Fatal("protected event ordering changed")
	}
	for i := len(s.queue); i < cap(s.queueStorage); i++ {
		if s.queueStorage[:cap(s.queueStorage)][i].Seq != 0 {
			t.Fatal("evicted event retained outside queue")
		}
	}
}
