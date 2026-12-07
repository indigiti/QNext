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
	if cap(subscriber.queueStorage) != subscriber.maxProtected {
		t.Fatal("first event did not reserve bounded storage")
	}
	got, ok := subscriber.next()
	if !ok || got.Seq != event.Seq || !got.Bar.Final {
		t.Fatalf("first protected event changed: %+v", got)
	}
	if cap(subscriber.queue) != subscriber.maxProtected {
		t.Fatal("subscriber did not retain allocated queue")
	}
}
