package stream

import (
	"bytes"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

func TestSharedLiveEncodingMatchesWireJSON(t *testing.T) {
	event := BarEvent{
		StreamID: "stream",
		Seq:      17,
		Bar: domain.Bar{
			InstrumentID: "QNEXT:NIFTY-SYN",
			Timeframe:    "5s",
			OpenTime:     time.Unix(1700000000, 0),
			Open:         25000,
			High:         25010,
			Low:          24990,
			Close:        25005,
			Volume:       125,
			Final:        true,
			Revision:     2,
		},
	}
	message := updateMessage(event)
	var want bytes.Buffer
	if err := json.NewEncoder(&want).Encode(message); err != nil {
		t.Fatal(err)
	}
	var cache sharedLiveEncoding
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := cache.bytes(message); !bytes.Equal(got, want.Bytes()) {
				t.Errorf("shared wire payload differs: %s", got)
			}
		}()
	}
	wg.Wait()
}
