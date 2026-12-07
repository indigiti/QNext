package history

import (
	"fmt"
	"testing"
	"time"
)

func TestCurrentDayHydrationDoesNotBlockUnrelatedStripe(t *testing.T) {
	store := New(t.TempDir())
	day := time.Now().UTC()
	first := store.cache.loadLock(cacheSeriesKey("A", "5s"))
	var second string
	for i := 0; i < 64; i++ {
		id := fmt.Sprintf("B%d", i)
		if store.cache.loadLock(cacheSeriesKey(id, "5s")) != first {
			second = id
			break
		}
	}
	if second == "" {
		t.Fatal("could not select unrelated stripe")
	}
	first.Lock()
	defer first.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := store.loadCurrentDay(second, "5s", day)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("unrelated series blocked on hydration stripe")
	}
}
