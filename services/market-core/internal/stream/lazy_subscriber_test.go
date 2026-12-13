package stream

import (
	"testing"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestSubscriberAllocatesBacklogOnFirstLiveEvent(t *testing.T) {
	subscriber := newSubscriberState(8)
	if cap(subscriber.queueStorage) != 0 {
		t.Fatal("unused subscriber allocated a live queue")
	}
	event := BarEvent{Seq: 1, Bar: domain.Bar{Final: true}}
	if result := subscriber.enqueue(event); result.overflow {
		t.Fatal("first protected event overflowed")
	}
	if cap(subscriber.queueStorage) != 8 {
		t.Fatal("first event should reserve only the small initial queue")
	}
	got, ok := subscriber.next()
	if !ok || got.Seq != event.Seq || !got.Bar.Final {
		t.Fatalf("first protected event changed: %+v", got)
	}
	if cap(subscriber.queue) != 8 {
		t.Fatal("subscriber did not retain allocated queue")
	}
}

func TestSubscriberBacklogGrowsOnlyAsRequired(t *testing.T) {
	s := newSubscriberState(128)
	for i := 1; i <= s.maxProtected; i++ {
		result := s.enqueue(BarEvent{Seq: uint64(i), Bar: domain.Bar{Final: true}})
		if result.overflow || cap(s.queueStorage) > s.maxProtected || cap(s.queueStorage) < i {
			t.Fatalf("backlog growth at %d: %+v capacity %d", i, result, cap(s.queueStorage))
		}
	}
	if !s.enqueue(BarEvent{Bar: domain.Bar{Final: true}}).overflow {
		t.Fatal("protected bound no longer enforced")
	}
	for i := 1; i <= s.maxProtected; i++ {
		event, ok := s.next()
		if !ok || event.Seq != uint64(i) || !event.Bar.Final {
			t.Fatalf("protected order changed at %d", i)
		}
	}
	if len(s.queue) != 0 || cap(s.queueStorage) != s.maxProtected {
		t.Fatal("grown storage was not reusable")
	}
}
