package history

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/candle"
	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/pipeline"
)

const derivedFixtureID = "NSE:NIFTY50"

func derivedFixture(t testing.TB, store *Store, day time.Time, omit int) {
	t.Helper()
	open, closeAt := candle.InstrumentSessionBounds(derivedFixtureID, day.Add(10*time.Hour))
	bars := make([]domain.Bar, 0, int(closeAt.Sub(open)/time.Minute))
	for i, at := 0, open; at.Before(closeAt); i, at = i+1, at.Add(time.Minute) {
		if i == omit {
			continue
		}
		bars = append(bars, domain.Bar{
			InstrumentID: derivedFixtureID, Timeframe: "1m", OpenTime: at,
			CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: 5, VolumeSource: "FUTURES_PROXY", VolumeStatus: "OBSERVED",
			Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture",
			SourceSequence: uint64(i + 1), CreatedAt: at.Add(time.Minute),
		})
	}
	if err := store.appendSameFileBatch(bars); err != nil {
		t.Fatal(err)
	}
}

func TestDerivedReaderClosedDayAndCacheInvalidation(t *testing.T) {
	store := New(t.TempDir())
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	end := day.AddDate(0, 0, 1)
	derivedFixture(t, store, day, -1)
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(bars) != 75 || bars[0].Volume != 25 || !bars[0].Final {
		t.Fatalf("derived day: count=%d err=%v", len(bars), err)
	}
	bars[0].Volume = -1
	cached, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(cached) != 75 || cached[0].Volume != 25 || reader.Stats().Hits != 1 {
		t.Fatal("cache is not immutable or was not reused")
	}
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	correction := source[0]
	correction.Volume = 12
	correction.Revision = 1
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	updated, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(updated) != 75 || updated[0].Volume != 32 {
		t.Fatal("canonical correction did not invalidate derived cache")
	}
	if reader.Stats().Loads != 2 {
		t.Fatal("expected two source reconstructions")
	}
	persisted := updated[0]
	persisted.Volume = 99
	persisted.Revision = 9
	if err := store.AppendBar(persisted); err != nil {
		t.Fatal(err)
	}
	existing, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(existing) != 1 || existing[0].Volume != 99 {
		t.Fatal("existing partial or corrected history must remain authoritative")
	}
}

func TestDerivedReaderRefusesIncompleteClosedDay(t *testing.T) {
	store := New(t.TempDir())
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, 1)
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || len(bars) != 0 {
		t.Fatal("incomplete source day must not be reconstructed")
	}

}

func TestDerivedReaderExistingEmptyFileAndRangeBound(t *testing.T) {
	store := New(t.TempDir())
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	path := store.dayPath(derivedFixtureID, "5m", day)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
	if err != nil || len(bars) != 0 {
		t.Fatal("empty target file is authoritative")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	bars, err = reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 31))
	if err != nil || len(bars) != 0 || reader.Stats().Loads != 0 {
		t.Fatal("derived work outside the latest 30 requested partitions must remain bounded")
	}
}

func TestDerivedReaderCoalescesIdenticalConcurrentRequest(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	started, release := make(chan struct{}), make(chan struct{})
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe,
		func(id, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
			close(started)
			<-release
			return pipeline.ReconstructClosedIntraday(id, target, source, policy)
		})
	type result struct {
		count int
		err   error
	}
	results := make(chan result, 2)
	read := func() {
		bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 1))
		results <- result{len(bars), err}
	}
	go read()
	<-started
	go read()
	deadline := time.Now().Add(250 * time.Millisecond)
	for reader.Stats().Joined == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	close(release)
	for i := 0; i < 2; i++ {
		got := <-results
		if got.err != nil || got.count != 75 {
			t.Fatalf("concurrent read: %+v", got)
		}
	}
	if stats := reader.Stats(); stats.Loads != 1 || stats.Joined != 1 {
		t.Fatalf("expected single shared reconstruction: %+v", stats)
	}
}

func TestDerivedReaderRetainedWindow(t *testing.T) {
	store := New(t.TempDir())
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	last := day.AddDate(0, 0, 28)
	derivedFixture(t, store, day, -1)
	derivedFixture(t, store, last, -1)
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.AddDate(0, 0, 30))
	if err != nil || len(bars) != 150 || reader.Stats().Loads != 2 {
		t.Fatalf("30-day read: count=%d err=%v stats=%+v", len(bars), err, reader.Stats())
	}
	longRange, err := reader.LoadRange(derivedFixtureID, "5m", day.AddDate(0, 0, -60), day.AddDate(0, 0, 30))
	if err != nil || len(longRange) != 150 {
		t.Fatalf("long query must include the retained window: count=%d err=%v", len(longRange), err)
	}
	for _, date := range []time.Time{day, last} {
		if !reader.targetAbsent(derivedFixtureID, "5m", date) {
			t.Fatal("read persisted a derived file")
		}
	}
}

func TestDerivedReaderCurrentPrefix(t *testing.T) {
	// Directly exercise the current-prefix path with fixed, already elapsed
	// timestamps so the test is independent of trading hours and wall clock.
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	for _, omit := range []int{-1, 2} {
		store := New(t.TempDir())
		reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
		open, _ := candle.InstrumentSessionBounds(derivedFixtureID, day.Add(10*time.Hour))
		var source []domain.Bar
		for i := 0; i < 12; i++ {
			if i == omit {
				continue
			}
			at := open.Add(time.Duration(i) * time.Minute)
			source = append(source, domain.Bar{InstrumentID: derivedFixtureID, Timeframe: "1m", OpenTime: at,
				CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
				Volume: 5, VolumeSource: "FUTURES_PROXY", VolumeStatus: "OBSERVED",
				Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture", CreatedAt: at.Add(time.Minute)})
		}
		if err := store.appendSameFileBatch(source); err != nil {
			t.Fatal(err)
		}
		bars, err := reader.loadDerivedDay(derivedFixtureID, "1m", "5m", day, true)
		if err != nil {
			t.Fatal(err)
		}
		if omit >= 0 {
			if len(bars) != 0 {
				t.Fatal("gap in prefix accepted")
			}
			continue
		}
		if len(bars) != 2 || bars[0].Volume != 25 || !bars[1].Final {
			t.Fatalf("expected two complete buckets, got %+v", bars)
		}
		if !reader.targetAbsent(derivedFixtureID, "5m", day) {
			t.Fatal("derived prefix was persisted")
		}
	}
}

func TestDerivedReaderExplicitUTCDirectMarket(t *testing.T) {
	store := New(t.TempDir())
	id := "OKX:BTC-USDT-SWAP"
	// Use a closed UTC day inside the retained window, including weekends.
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	source := make([]domain.Bar, 1440)
	for i := range source {
		at := day.Add(time.Duration(i) * time.Minute)
		source[i] = domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at,
			CloseTime: at.Add(time.Minute), Open: 100, High: 103, Low: 99, Close: 102,
			Volume: 2, Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture", CreatedAt: at.Add(time.Minute)}
	}
	if err := store.appendSameFileBatch(source); err != nil {
		t.Fatal(err)
	}
	unknown := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if bars, err := unknown.LoadRange(id, "5m", day, day.Add(24*time.Hour)); err != nil || len(bars) != 0 {
		t.Fatalf("unregistered direct instrument reconstructed: %d %v", len(bars), err)
	}
	ids := map[string]bool{id: true}
	reader := NewDerivedReaderWithUTCInstruments(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, ids)
	delete(ids, id)
	bars, err := reader.LoadRange(id, "5m", day, day.Add(24*time.Hour))
	if err != nil || len(bars) != 288 {
		t.Fatalf("UTC history: %d %v", len(bars), err)
	}
	for i, bar := range bars {
		if !bar.OpenTime.Equal(day.Add(time.Duration(i)*5*time.Minute)) || bar.Volume != 10 || bar.Open != 100 || bar.High != 103 || bar.Low != 99 || bar.Close != 102 || !bar.Final {
			t.Fatalf("incorrect UTC rollup: %+v", bar)
		}
	}
	if !reader.targetAbsent(id, "5m", day) {
		t.Fatal("read persisted derived bars")
	}
}

func TestDerivedReaderUTCGapsDoNotInventCandles(t *testing.T) {
	store := New(t.TempDir())
	id := "OKX:BTC-USDT-SWAP"
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	start := day.Add(12 * time.Hour)
	var source []domain.Bar
	for i := 0; i < 15; i++ {
		if i == 7 {
			continue
		}
		at := start.Add(time.Duration(i) * time.Minute)
		source = append(source, domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at,
			CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: 1, Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture"})
	}
	if err := store.appendSameFileBatch(source); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReaderWithUTCInstruments(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, map[string]bool{id: true})
	bars, err := reader.LoadRange(id, "5m", day, day.Add(24*time.Hour))
	if err != nil || len(bars) != 2 || !bars[0].OpenTime.Equal(start) || !bars[1].OpenTime.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("gap must not be filled or suppress complete adjacent buckets: %+v %v", bars, err)
	}
}

func TestDerivedReaderWaitsForDistinctConcurrentDay(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	started, release := make(chan struct{}), make(chan struct{})
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe,
		func(id, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
			if target == "5m" {
				close(started)
				<-release
			}
			return pipeline.ReconstructClosedIntraday(id, target, source, policy)
		})
	first, second := make(chan int, 1), make(chan int, 1)
	go func() {
		bars, _ := reader.LoadRange(derivedFixtureID, "5m", day, day.Add(24*time.Hour))
		first <- len(bars)
	}()
	<-started
	go func() {
		bars, _ := reader.LoadRange(derivedFixtureID, "3m", day, day.Add(24*time.Hour))
		second <- len(bars)
	}()
	// The distinct request must not immediately return empty while the
	// first builder owns the slot. Release it before the 500ms deadline.
	select {
	case count := <-second:
		close(release)
		<-first
		t.Fatalf("distinct request returned early: %d", count)
	case <-time.After(20 * time.Millisecond):
		close(release)
	}
	if a, b := <-first, <-second; a != 75 || b != 125 {
		t.Fatalf("distinct reconstruction: %d %d", a, b)
	}
}

func TestDerivedReaderUTCRecoveredVolumeAndQualityGaps(t *testing.T) {
	store := New(t.TempDir())
	id := "OKX:BTC-USDT-SWAP"
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	start := day.Add(12 * time.Hour)
	var source []domain.Bar
	for i := 0; i < 15; i++ {
		at := start.Add(time.Duration(i) * time.Minute)
		quality := domain.QualityRecovered
		if i == 7 {
			quality = domain.QualityDegraded
		}
		source = append(source, domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at,
			CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: 2, VolumeSource: "OKX_BTC_CONTRACT_TRADES", VolumeStatus: "OBSERVED",
			Final: true, Quality: quality, AuthorityProvider: "okx", Recovered: true})
	}
	if err := store.appendSameFileBatch(source); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReaderWithUTCInstruments(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, map[string]bool{id: true})
	bars, err := reader.LoadRange(id, "5m", day, day.Add(24*time.Hour))
	if err != nil || len(bars) != 2 || bars[0].Volume != 10 || bars[0].VolumeSource != "OKX_BTC_CONTRACT_TRADES" ||
		bars[0].VolumeStatus != "OBSERVED" || !bars[1].OpenTime.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("recovered direct volume or quality gap incorrect: %+v %v", bars, err)
	}
}

func TestMinuteOnlyIndianHistoryRetainsEquityVolume(t *testing.T) {
	store := New(t.TempDir())
	id := "BSE:RELIANCE"
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	start, _ := candle.InstrumentSessionBounds(id, day.Add(10*time.Hour))
	var source []domain.Bar
	for i := 0; i < 15; i++ {
		if i == 7 {
			continue
		}
		at := start.Add(time.Duration(i) * time.Minute)
		source = append(source, domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at,
			CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: 3, VolumeSource: "UPSTOX_EQUITY_HISTORICAL", VolumeStatus: "OBSERVED",
			Final: true, Quality: domain.QualityRecovered, AuthorityProvider: "upstox", Recovered: true})
	}
	if err := store.appendSameFileBatch(source); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if got, err := reader.LoadRange(id, "5m", day, day.Add(24*time.Hour)); err != nil || len(got) != 0 {
		t.Fatal("unregistered Indian historical source must keep existing strict policy")
	}
	reader.RegisterMinuteOnlyInstruments(map[string]bool{id: true})
	got, err := reader.LoadRange(id, "5m", day, day.Add(24*time.Hour))
	if err != nil || len(got) != 2 || got[0].Volume != 15 || got[0].VolumeSource != "UPSTOX_EQUITY_HISTORICAL" ||
		got[0].VolumeStatus != "OBSERVED" || !got[1].OpenTime.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("equity history rollup or gap incorrect: %+v %v", got, err)
	}
	if !reader.targetAbsent(id, "5m", day) {
		t.Fatal("historical watchlist created an unnecessary derived file")
	}
	if bars, err := reader.LoadRange(id, "15s", day, day.Add(24*time.Hour)); err != nil || len(bars) != 0 {
		t.Fatal("historical minute watchlist cannot invent subminute data")
	}
}

func TestDerivedCacheResidentBarBound(t *testing.T) {
	r := &DerivedReader{cache: make(map[derivedDayKey]derivedDay)}
	a := derivedDayKey{id: "a"}
	b := derivedDayKey{id: "b"}
	now := time.Now()
	r.storeCached(a, derivedDay{bars: make([]domain.Bar, 20000), at: now})
	r.storeCached(b, derivedDay{bars: make([]domain.Bar, 20000), at: now.Add(time.Second)})
	if r.cachedBars != 20000 || len(r.cache) != 1 {
		t.Fatal("resident record budget exceeded")
	}
	r.storeCached(b, derivedDay{bars: make([]domain.Bar, 10), at: now})
	if r.cachedBars != 10 {
		t.Fatal("replacement double counted")
	}
	r.removeCached(b)
	if r.cachedBars != 0 || len(r.cache) != 0 {
		t.Fatal("invalidation did not release accounting")
	}
}

func TestDerivedCacheExpiresIdleRecords(t *testing.T) {
	r := &DerivedReader{cache: make(map[derivedDayKey]derivedDay)}
	now := time.Now()
	closed := derivedDayKey{id: "closed"}
	live := derivedDayKey{id: "live", current: true}
	r.storeCached(closed, derivedDay{bars: make([]domain.Bar, 3), at: now.Add(-time.Minute)})
	r.storeCached(live, derivedDay{bars: make([]domain.Bar, 4), at: now.Add(-6 * time.Second)})
	r.expireCached(now)
	if r.cachedBars != 0 || len(r.cache) != 0 {
		t.Fatal("expired records retained")
	}
	r.storeCached(closed, derivedDay{bars: make([]domain.Bar, 1), at: now})
	r.expireCached(now.Add(10 * time.Second))
	if r.cachedBars != 1 {
		t.Fatal("valid closed-day cache was removed")
	}
}

func TestDerivedDecodedBudgetIncludesGzipAndPlainOverlay(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	path := store.dayPath(derivedFixtureID, "1m", day)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var zipped bytes.Buffer
	writer := gzip.NewWriter(&zipped)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".gz", zipped.Bytes(), 0640); err != nil {
		t.Fatal(err)
	}
	first := bytes.SplitN(raw, []byte("\n"), 2)[0]
	var row barRecord
	if err := json.Unmarshal(first, &row); err != nil {
		t.Fatal(err)
	}
	row.Volume = 99
	row.Revision = 1
	overlay, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	overlay = append(overlay, '\n')
	if err := os.WriteFile(path, overlay, 0640); err != nil {
		t.Fatal(err)
	}
	budget := int64(len(raw) + len(overlay))
	bars, err := store.loadDayDisk(derivedFixtureID, "1m", day, &budget)
	if err != nil || budget != 0 || len(bars) != 375 || bars[0].Volume != 99 {
		t.Fatalf("exact combined budget/overlay failed: %d %d %v", budget, len(bars), err)
	}
	budget = int64(len(raw) + len(overlay) - 1)
	if bars, err := store.loadDayDisk(derivedFixtureID, "1m", day, &budget); err == nil || bars != nil {
		t.Fatal("partial budget-exhausted result was accepted")
	}
	// Ordinary canonical reads remain unchanged.
	bars, err = store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(bars) != 375 || bars[0].Volume != 99 {
		t.Fatal("ordinary read changed")
	}
	if err := os.WriteFile(path+".ref", []byte("{}"), 0640); err != nil {
		t.Fatal(err)
	}
	if _, ok := derivedSourceFiles(path); ok {
		t.Fatal("retired canonical source admitted")
	}
	budget = int64(derivedMaxSourceBytes)
	if _, err := store.loadDayDisk(derivedFixtureID, "1m", day, &budget); err == nil {
		t.Fatal("bounded read followed retired source")
	}
}

func TestIndianReadPreviewPreservesMixedHistoryAndGaps(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	end := day.AddDate(0, 0, 1)
	derivedFixture(t, store, day, 1)
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if err := reader.EnableIndianPartialTargetsFrom(day, map[string]bool{derivedFixtureID: true}); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(bars) != 74 {
		t.Fatalf("complete independent buckets not recovered: %d %v", len(bars), err)
	}
	persisted := bars[0]
	persisted.Volume = 99
	persisted.Revision = 2
	persisted.Corrected = true
	if err := store.AppendBar(persisted); err != nil {
		t.Fatal(err)
	}
	mixed, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(mixed) != 74 || mixed[0].Volume != 99 || mixed[0].Revision != 2 {
		t.Fatal("mixed history lost persisted authority or complete buckets")
	}
	legacy := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	old, err := legacy.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(old) != 1 || old[0].Volume != 99 {
		t.Fatal("legacy reader contract changed")
	}
	if err := reader.EnableIndianPartialTargetsFrom(day.Add(time.Minute), map[string]bool{derivedFixtureID: true}); err == nil {
		t.Fatal("intraday cutover accepted")
	}
}

func TestDerivedReaderPreservesTargetWrittenDuringReconstruction(t *testing.T) {
	for _, mode := range []string{"legacy", "mixed"} {
		t.Run(mode, func(t *testing.T) {
			store := New(t.TempDir())
			day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
			derivedFixture(t, store, day, -1)
			reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe,
				func(id, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
					bars, incomplete, err := pipeline.ReconstructClosedIntraday(id, target, source, policy)
					if err != nil || len(bars) == 0 {
						t.Fatalf("fixture reconstruction failed: %v", err)
					}
					correction := bars[0]
					correction.Volume = 99
					correction.Revision = 2
					correction.Corrected = true
					if err := store.AppendBar(correction); err != nil {
						t.Fatal(err)
					}
					return bars, incomplete, nil
				})
			want := 1
			if mode == "mixed" {
				if err := reader.EnableIndianPartialTargetsFrom(day, map[string]bool{derivedFixtureID: true}); err != nil {
					t.Fatal(err)
				}
				want = 75
			}
			bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.Add(24*time.Hour))
			if err != nil || len(bars) != want || bars[0].Revision != 2 || bars[0].Volume != 99 {
				t.Fatalf("concurrent persisted correction lost: count=%d err=%v", len(bars), err)
			}
		})
	}
}

func TestDerivedReaderReportsFailedSourceRatherThanEmptySuccess(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	path := store.dayPath(derivedFixtureID, "1m", day)
	if err := os.WriteFile(path, []byte("invalid-json\n"), 0640); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.Add(24*time.Hour))
	if len(bars) != 0 || !errors.Is(err, domain.ErrDerivedHistoryUnavailable) || reader.Stats().Failures != 1 {
		t.Fatalf("corrupt canonical source returned successful history: %d %v", len(bars), err)
	}
}

func TestDerivedReaderReportsAdmissionTimeout(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	started, release := make(chan struct{}), make(chan struct{})
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe,
		func(id, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
			close(started)
			<-release
			return pipeline.ReconstructClosedIntraday(id, target, source, policy)
		})
	done := make(chan error, 1)
	go func() {
		_, err := reader.LoadRange(derivedFixtureID, "5m", day, day.Add(24*time.Hour))
		done <- err
	}()
	<-started
	bars, err := reader.LoadRange(derivedFixtureID, "3m", day, day.Add(24*time.Hour))
	close(release)
	if buildErr := <-done; buildErr != nil {
		t.Fatal(buildErr)
	}
	if len(bars) != 0 || !errors.Is(err, domain.ErrDerivedHistoryUnavailable) || reader.Stats().Failures != 1 {
		t.Fatalf("busy reader reported empty success: %d %v", len(bars), err)
	}
}

func TestDerivedReaderRetriesChangedSourceOnce(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	calls := 0
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe,
		func(id, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
			calls++
			bar := source[0]
			bar.Revision++
			bar.Volume++
			if err := store.AppendBar(bar); err != nil {
				return nil, 0, err
			}
			return pipeline.ReconstructClosedIntraday(id, target, source, policy)
		})
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, day.Add(24*time.Hour))
	if calls != 2 || len(bars) != 0 || !errors.Is(err, domain.ErrDerivedHistoryUnavailable) {
		t.Fatalf("unstable source did not fail after one retry: %d %d %v", calls, len(bars), err)
	}
}

func TestDerivedSourceSharedAcrossTargetsAndInvalidatedByCorrection(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, day, -1)
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	end := day.Add(24 * time.Hour)
	for _, tf := range []string{"5m", "3m"} {
		bars, err := reader.LoadRange(derivedFixtureID, tf, day, end)
		if err != nil || len(bars) == 0 {
			t.Fatalf("reconstruct %s: %d %v", tf, len(bars), err)
		}
	}
	stats := reader.Stats()
	if stats.SourceLoads != 1 || stats.SourceHits != 1 || stats.SourceBars != 375 {
		t.Fatalf("expected shared canonical hydration: %+v", stats)
	}
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil {
		t.Fatal(err)
	}
	source[0].Volume += 11
	source[0].Revision++
	if err := store.AppendBar(source[0]); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.LoadRange(derivedFixtureID, "5m", day, end)
	if err != nil || len(bars) != 75 || bars[0].Volume != 36 {
		t.Fatalf("shared source ignored correction: %+v %v", bars, err)
	}
	if stats := reader.Stats(); stats.SourceLoads != 2 {
		t.Fatalf("source correction did not invalidate cache: %+v", stats)
	}
}

func TestIndianPartialReconstructionUsesDurableSourceNotQueuedCorrection(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) == 0 {
		t.Fatal("source fixture", err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 100
	correction.Corrected = true
	// Simulate a queued final that has not reached durable storage.
	store.observeBar(correction)
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if err := reader.EnableIndianPartialTargetsFrom(day, map[string]bool{derivedFixtureID: true}); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.loadDerivedDay(derivedFixtureID, "1m", "5m", day, true)
	if err != nil || len(bars) != 75 || bars[0].Volume != 25 {
		t.Fatalf("undurable correction contaminated derived history: %v", err)
	}
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	bars, err = reader.loadDerivedDay(derivedFixtureID, "1m", "5m", day, true)
	if err != nil || len(bars) != 75 || bars[0].Volume != 125 {
		t.Fatalf("durable correction not reflected: %v", err)
	}
}

func TestLegacyCurrentMinuteDerivedCacheUsesOnlyDurableRevisions(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
	derivedFixture(t, store, day, -1)
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) != 375 {
		t.Fatal("source fixture", err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 100
	correction.Corrected = true
	store.observeBar(correction)
	// No partial-target or permanent-history activation. A queued revision
	// must not enter a derived cache keyed by unchanged physical identity.
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	for _, tf := range []string{"5m", "3m", "5m"} {
		bars, err := reader.loadDerivedDay(derivedFixtureID, "1m", tf, day, true)
		want := float64(25)
		if tf == "3m" {
			want = 15
		}
		if err != nil || len(bars) == 0 || bars[0].Volume != want {
			t.Fatalf("queued correction contaminated %s: %v", tf, err)
		}
	}
	if stats := reader.Stats(); stats.SourceLoads != 1 || stats.SourceHits != 1 || stats.Hits != 1 {
		t.Fatalf("durable source and target cache not shared: %+v", stats)
	}
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	bars, err := reader.loadDerivedDay(derivedFixtureID, "1m", "5m", day, true)
	if err != nil || len(bars) != 75 || bars[0].Volume != 125 {
		t.Fatalf("durable correction not reflected: %v", err)
	}
}

func TestLiveDurableSourceSharedAcrossTargetsAndCorrections(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	store.cache.now = func() time.Time { return day.Add(12 * time.Hour) }
	derivedFixture(t, store, day, -1)
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	if err := reader.EnableIndianPartialTargetsFrom(day, map[string]bool{derivedFixtureID: true}); err != nil {
		t.Fatal(err)
	}
	for _, tf := range []string{"5m", "3m", "15m"} {
		bars, err := reader.loadDerivedDay(derivedFixtureID, "1m", tf, day, true)
		if err != nil || len(bars) == 0 {
			t.Fatalf("live reconstruct %s: %d %v", tf, len(bars), err)
		}
	}
	if stats := reader.Stats(); stats.SourceLoads != 1 || stats.SourceHits != 2 || stats.SourceBars != 375 {
		t.Fatalf("expected one durable live source hydration: %+v", stats)
	}
	source, err := store.LoadDay(derivedFixtureID, "1m", day)
	if err != nil || len(source) == 0 {
		t.Fatal("source fixture", err)
	}
	correction := source[0]
	correction.Revision++
	correction.Volume += 100
	store.observeBar(correction)
	bars, err := reader.loadDerivedDay(derivedFixtureID, "1m", "10m", day, true)
	if err != nil || len(bars) == 0 || bars[0].Volume != 50 {
		t.Fatalf("queued revision entered shared source: %v", err)
	}
	if err := store.AppendBar(correction); err != nil {
		t.Fatal(err)
	}
	bars, err = reader.loadDerivedDay(derivedFixtureID, "1m", "10m", day, true)
	if err != nil || len(bars) == 0 || bars[0].Volume != 150 {
		t.Fatalf("durable revision not reflected: %v", err)
	}
	if stats := reader.Stats(); stats.SourceLoads != 2 || stats.SourceHits != 3 {
		t.Fatalf("live source not invalidated: %+v", stats)
	}
}

func TestRecentDerivedRangePagesOlderCanonicalHistory(t *testing.T) {
	store := New(t.TempDir())
	// More than 30 partitions apart; only the two populated days should
	// contribute. Wide requests must not silently lose older derived bars.
	older := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	derivedFixture(t, store, older, -1)
	derivedFixture(t, store, newer, -1)
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	bars, err := reader.LoadRecentRange(derivedFixtureID, "5m", older, newer.Add(24*time.Hour), 80)
	if err != nil || len(bars) != 80 {
		t.Fatalf("paged history: %d %v", len(bars), err)
	}
	if !bars[0].OpenTime.Before(newer) || bars[4].OpenTime.After(newer) || bars[5].OpenTime.Before(newer) {
		t.Fatalf("older canonical partition not preserved: %s %s %s", bars[0].OpenTime, bars[4].OpenTime, bars[5].OpenTime)
	}
	for i := 1; i < len(bars); i++ {
		if !bars[i].OpenTime.After(bars[i-1].OpenTime) {
			t.Fatal("paged history is not strictly chronological")
		}
	}
	// A narrow limit needs only the newest page, not the corrupt older day.
	if err := os.WriteFile(store.dayPath(derivedFixtureID, "1m", older), []byte("bad\n"), 0640); err != nil {
		t.Fatal(err)
	}
	bars, err = reader.LoadRecentRange(derivedFixtureID, "5m", older, newer.Add(24*time.Hour), 5)
	if err != nil || len(bars) != 5 || bars[0].OpenTime.Before(newer) {
		t.Fatalf("newest limited range scanned unnecessary older files: %d %v", len(bars), err)
	}
}

func TestDerivedReaderIndependentPartitionsBuildConcurrently(t *testing.T) {
	store := New(t.TempDir())
	firstDay := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	secondDay := firstDay.AddDate(0, 0, 1)
	derivedFixture(t, store, firstDay, -1)
	derivedFixture(t, store, secondDay, -1)
	started, release := make(chan struct{}), make(chan struct{})
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe,
		func(id, target string, source []domain.Bar, policy *candle.Engine) ([]domain.Bar, int, error) {
			if len(source) > 0 && source[0].OpenTime.Before(secondDay) {
				close(started)
				<-release
			}
			return pipeline.ReconstructClosedIntraday(id, target, source, policy)
		})
	first := make(chan int, 1)
	defer func() {
		close(release)
		select {
		case <-first:
		case <-time.After(5 * time.Second):
			t.Error("first reconstruction did not finish")
		}
	}()
	go func() {
		bars, _ := reader.LoadRange(derivedFixtureID, "5m", firstDay, secondDay)
		first <- len(bars)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first reconstruction did not start")
	}
	second := make(chan int, 1)
	go func() {
		bars, _ := reader.LoadRange(derivedFixtureID, "5m", secondDay, secondDay.AddDate(0, 0, 1))
		second <- len(bars)
	}()
	select {
	case count := <-second:
		if count != 75 {
			t.Fatalf("independent partition returned %d bars", count)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("independent partition blocked")
	}
}

func TestAdditionalUTCReadOnlyFeedCannotInheritMixedDayCutover(t *testing.T) {
	store := New(t.TempDir())
	reader := NewDerivedReaderWithUTCInstruments(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday, map[string]bool{"OKX:TEST": true})
	reader.RegisterUTCReadOnlyInstruments(map[string]bool{"BITUNIX:TEST": true})
	day := time.Now().UTC().Truncate(24 * time.Hour)
	if err := reader.EnableUTCPartialTargetsFrom(day); err != nil {
		t.Fatal(err)
	}
	if !reader.utcInstrument("BITUNIX:TEST") {
		t.Fatal("registered UTC read-only feed excluded")
	}
	if reader.utcIDs["BITUNIX:TEST"] {
		t.Fatal("read-only feed inherited partial cutover authority")
	}
}

func TestSubminuteReadRepairPreservesStoredTargetsAndSourceGaps(t *testing.T) {
	store := New(t.TempDir())
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	open, _ := candle.InstrumentSessionBounds(derivedFixtureID, day.Add(10*time.Hour))
	var source []domain.Bar
	for i := 0; i < 9; i++ {
		if i == 4 {
			continue
		}
		at := open.Add(time.Duration(i) * 5 * time.Second)
		source = append(source, domain.Bar{InstrumentID: derivedFixtureID, Timeframe: "5s", OpenTime: at,
			CloseTime: at.Add(5 * time.Second), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: 2, Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture"})
	}
	if err := store.appendSameFileBatch(source); err != nil {
		t.Fatal(err)
	}
	stored := source[0]
	stored.Timeframe = "15s"
	stored.CloseTime = open.Add(15 * time.Second)
	stored.Volume = 9
	if err := store.AppendBar(stored); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	bars, err := reader.LoadRange(derivedFixtureID, "15s", day, day.Add(24*time.Hour))
	if err != nil || len(bars) != 2 || bars[0].Volume != 9 || bars[1].Volume != 6 ||
		!bars[1].OpenTime.Equal(open.Add(30*time.Second)) {
		t.Fatalf("expected stored target plus exact third bucket, not missing middle: %+v %v", bars, err)
	}
	physical, err := store.LoadDay(derivedFixtureID, "15s", day)
	if err != nil || len(physical) != 1 || physical[0].Volume != 9 {
		t.Fatalf("read repair modified physical history: %+v %v", physical, err)
	}
}

func TestUTCSubminuteReadRepairPreservesExistingAndMissingChildren(t *testing.T) {
	for _, id := range []string{"OKX:XAU-USDT-SWAP", "BITUNIX:BTCUSDT"} {
		t.Run(id, func(t *testing.T) {
			store := New(t.TempDir())
			day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
			start := day.Add(12 * time.Hour)
			var source []domain.Bar
			for i := 0; i < 9; i++ {
				if i == 4 {
					continue
				}
				at := start.Add(time.Duration(i) * 5 * time.Second)
				source = append(source, domain.Bar{InstrumentID: id, Timeframe: "5s", OpenTime: at,
					CloseTime: at.Add(5 * time.Second), Open: 100, High: 102, Low: 99, Close: 101,
					Volume: 2, Final: true, Quality: domain.QualityGood, AuthorityProvider: "fixture"})
			}
			if err := store.appendSameFileBatch(source); err != nil {
				t.Fatal(err)
			}
			stored := source[0]
			stored.Timeframe = "15s"
			stored.CloseTime = start.Add(15 * time.Second)
			stored.Volume = 9
			if err := store.AppendBar(stored); err != nil {
				t.Fatal(err)
			}
			reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
			reader.RegisterUTCReadOnlyInstruments(map[string]bool{id: true})
			bars, err := reader.LoadRange(id, "15s", day, day.Add(24*time.Hour))
			if err != nil || len(bars) != 2 || bars[0].Volume != 9 || bars[1].Volume != 6 ||
				!bars[1].OpenTime.Equal(start.Add(30*time.Second)) {
				t.Fatalf("read repair did not preserve stored target and source gap: %+v %v", bars, err)
			}
			physical, err := store.LoadDay(id, "15s", day)
			if err != nil || len(physical) != 1 || physical[0].Volume != 9 {
				t.Fatalf("read repair changed physical history: %+v %v", physical, err)
			}
		})
	}
}

func TestBitunixMinuteRollupPreservesObservedBaseVolume(t *testing.T) {
	store := New(t.TempDir())
	const id = "BITUNIX:BTCUSDT"
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	var source []domain.Bar
	for i := 0; i < 15; i++ {
		at := day.Add(time.Duration(i) * time.Minute)
		provider := "bitunix"
		if i == 7 {
			provider = "unverified"
		}
		source = append(source, domain.Bar{InstrumentID: id, Timeframe: "1m", OpenTime: at,
			CloseTime: at.Add(time.Minute), Open: 100, High: 102, Low: 99, Close: 101,
			Volume: 2, VolumeSource: "BITUNIX_BASE_TRADES", VolumeStatus: "OBSERVED",
			Final: true, Quality: domain.QualityRecovered, AuthorityProvider: provider, Recovered: true})
	}
	if err := store.appendSameFileBatch(source); err != nil {
		t.Fatal(err)
	}
	reader := NewDerivedReader(store, pipeline.HistoricalSourceTimeframe, pipeline.ReconstructClosedIntraday)
	reader.RegisterUTCReadOnlyInstruments(map[string]bool{id: true})
	bars, err := reader.LoadRange(id, "5m", day, day.Add(24*time.Hour))
	if err != nil || len(bars) != 2 || bars[0].Volume != 10 || bars[0].VolumeSource != "BITUNIX_BASE_TRADES" ||
		bars[0].VolumeStatus != "OBSERVED" || !bars[1].OpenTime.Equal(day.Add(10*time.Minute)) {
		t.Fatalf("Bitunix observed volume or invalid-provider gap incorrect: %+v %v", bars, err)
	}
}
