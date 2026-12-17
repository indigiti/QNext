package history

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/observability"
)

type persistRequest struct {
	bar      domain.Bar
	queuedAt time.Time
}

type persistActivity struct {
	InstrumentID string `json:"instrument_id"`
	Timeframe    string `json:"timeframe"`
	OpenTimeMS   int64  `json:"open_time_ms"`
	Operation    string `json:"operation"`
	StartedAtMS  int64  `json:"started_at_ms"`
}

type AsyncWriter struct {
	store    *Store
	queue    chan persistRequest
	closing  chan struct{} // admission closed, possibly still draining an accepted submission
	stop     chan struct{} // all accepted submissions have entered queue
	done     chan struct{}
	writeFn  func(domain.Bar) error
	batchFn  func([]domain.Bar) error
	submitMu sync.Mutex
	stopOnce sync.Once

	enqueued       atomic.Uint64
	writes         atomic.Uint64
	expired        atomic.Uint64
	durableBatches atomic.Uint64
	batchedRecords atomic.Uint64
	errors         atomic.Uint64
	lastQueuedAtMS atomic.Int64
	lastFlushAtMS  atomic.Int64
	activeSinceMS  atomic.Int64
	active         atomic.Pointer[persistActivity]

	admissionRejected atomic.Uint64
	writeRetries      atomic.Uint64

	errMu          sync.RWMutex
	lastError      string
	admissionError string
}

type PersistenceStats struct {
	Queued               int              `json:"queued"`
	Capacity             int              `json:"capacity"`
	Pending              uint64           `json:"pending"`
	Enqueued             uint64           `json:"enqueued"`
	Writes               uint64           `json:"writes"`
	Expired              uint64           `json:"expired"`
	DurableBatches       uint64           `json:"durable_batches"`
	BatchedRecords       uint64           `json:"batched_records"`
	Errors               uint64           `json:"errors"`
	LastQueuedAtMS       int64            `json:"last_queued_at_ms,omitempty"`
	LastFlushAtMS        int64            `json:"last_flush_at_ms,omitempty"`
	FlushLagMS           int64            `json:"flush_lag_ms"`
	OldestPendingAgeMS   int64            `json:"oldest_pending_age_ms"`
	LastError            string           `json:"last_error,omitempty"`
	IndependentAdmission bool             `json:"independent_admission,omitempty"`
	Active               *persistActivity `json:"active,omitempty"`

	AdmissionRejected uint64 `json:"admission_rejected"`
	WriteRetries      uint64 `json:"write_retries"`
}

var asyncRegistry = struct {
	sync.Mutex
	writers map[*Store]*AsyncWriter
}{writers: make(map[*Store]*AsyncWriter)}

func NewAsyncWriter(store *Store, capacity int) *AsyncWriter {
	return newAsyncWriter(store, capacity, false)
}

// NewBatchAsyncWriter groups only consecutive queued records for one file.
// No timer delays a lone final and the existing bounded queue backpressures.
func NewBatchAsyncWriter(store *Store, capacity int) *AsyncWriter {
	return newAsyncWriter(store, capacity, true)
}

func newAsyncWriter(store *Store, capacity int, batch bool) *AsyncWriter {
	if capacity <= 0 {
		capacity = 4096
	}
	writer := &AsyncWriter{
		store:   store,
		queue:   make(chan persistRequest, capacity),
		closing: make(chan struct{}),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	if store != nil {
		writer.writeFn = store.appendBarDisk
		if batch {
			writer.batchFn = store.appendSameFileBatch
		}
	}
	go writer.run()
	return writer
}

func (s *Store) AppendBarAsync(bar domain.Bar) error {
	if s == nil {
		return errors.New("history store is unavailable")
	}
	writer := asyncWriterFor(s)
	return writer.AppendBar(bar)
}

func (s *Store) FlushAsync(ctx context.Context) error {
	if s == nil {
		return nil
	}
	asyncRegistry.Lock()
	writer := asyncRegistry.writers[s]
	asyncRegistry.Unlock()
	if writer == nil {
		return nil
	}
	return writer.Flush(ctx)
}

// CloseAsync drains and stops this store's existing async writer without
// stopping unrelated stores. Call only after all producers have stopped.
// Keeping the closed writer registered prevents accidental reopening.
func (s *Store) CloseAsync(ctx context.Context) error {
	if s == nil {
		return nil
	}
	asyncRegistry.Lock()
	writer := asyncRegistry.writers[s]
	asyncRegistry.Unlock()
	if writer == nil {
		return nil
	}
	return writer.Close(ctx)
}

// PersistenceReadiness checks existing async writers without instantiating one.
func (s *Store) PersistenceReadiness() (bool, []string) {
	if s == nil || s.root == "" {
		return false, []string{"history_storage_unavailable"}
	}
	asyncRegistry.Lock()
	writer := asyncRegistry.writers[s]
	asyncRegistry.Unlock()
	if writer == nil {
		return true, nil
	}
	stats := writer.Stats()
	var reasons []string
	if (stats.Pending > 0 || stats.IndependentAdmission) && stats.LastError != "" {
		reasons = append(reasons, "history_persistence_error")
	}
	if stats.Pending > 0 && (stats.FlushLagMS >= 30000 || stats.OldestPendingAgeMS >= 30000) {
		reasons = append(reasons, "history_flush_lag")
	}
	if stats.Capacity > 0 && stats.Queued >= (stats.Capacity*9+9)/10 {
		reasons = append(reasons, "history_queue_pressure")
	}
	return len(reasons) == 0, reasons
}

func asyncWriterFor(store *Store) *AsyncWriter {
	asyncRegistry.Lock()
	defer asyncRegistry.Unlock()
	if writer := asyncRegistry.writers[store]; writer != nil {
		return writer
	}
	writer := NewBatchAsyncWriter(store, 4096)
	asyncRegistry.writers[store] = writer
	observability.SetHistorySource(func() any {
		return map[string]any{
			"cache":         store.CacheStats(),
			"persistence":   writer.Stats(),
			"stage_timings": store.persistStages.snapshot(),
		}
	})
	return writer
}

func snapshotAsyncWriters() []*AsyncWriter {
	asyncRegistry.Lock()
	defer asyncRegistry.Unlock()
	writers := make([]*AsyncWriter, 0, len(asyncRegistry.writers))
	for _, writer := range asyncRegistry.writers {
		writers = append(writers, writer)
	}
	return writers
}

func FlushAsyncWriters(ctx context.Context) error {
	for _, writer := range snapshotAsyncWriters() {
		if err := writer.Flush(ctx); err != nil {
			return err
		}
	}
	return nil
}

func CloseAsyncWriters(ctx context.Context) error {
	writers := snapshotAsyncWriters()
	// Stop admission for every store before waiting on any one disk.
	for _, writer := range writers {
		writer.beginClose()
	}
	for _, writer := range writers {
		if err := writer.Close(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (w *AsyncWriter) AppendBar(bar domain.Bar) error {
	if w == nil || w.store == nil || w.writeFn == nil {
		return errors.New("history async writer is unavailable")
	}
	if err := validateBar(bar); err != nil {
		return err
	}

	if w.store.writeExpired(bar, time.Now()) {
		return ErrHistoryExpired
	}

	// Fast rejection even when a previously accepted submission is blocked.
	select {
	case <-w.closing:
		return errors.New("history async writer is closed")
	default:
	}
	request := persistRequest{bar: bar, queuedAt: time.Now().UTC()}
	w.submitMu.Lock()
	defer w.submitMu.Unlock()
	select {
	case <-w.closing:
		return errors.New("history async writer is closed")
	default:
	}

	// A successful submission in independent mode survives loss of the
	// primary disk and process. A full/failed journal never acknowledges.
	if w.store.admission != nil {
		// Only this submitter can fill the queue while submitMu is held;
		// the worker can only drain it. Reserve room before journal fsync.
		// Never acknowledge a durable record and then block behind primary
		// replay. A full queue is an explicit, unadmitted failure.
		if len(w.queue) == cap(w.queue) {
			return w.recordAdmissionError(errors.New("independent history admission queue full"))
		}
		start := w.store.persistStages[stageAdmit].begin()
		err := w.store.admission.Admit(bar)
		w.store.persistStages[stageAdmit].end(start)
		if err != nil {
			return w.recordAdmissionError(err)
		}
		w.errMu.Lock()
		w.admissionError = ""
		w.errMu.Unlock()
	}

	// Make the finalized candle immediately visible to current-day history.
	// Persistence remains ordered behind the queue and never drops finals.
	if w.store.cache.maxBars > 0 && !w.store.omissionCandidate(bar) {
		w.store.observeBarWithPin(bar, true)
	} else {
		w.store.observeAcceptedBar(bar)
	}
	w.enqueued.Add(1)
	w.lastQueuedAtMS.Store(request.queuedAt.UnixMilli())
	w.queue <- request
	return nil
}

const maxHistoryBatch = 32

func (w *AsyncWriter) run() {
	defer close(w.done)
	if w.store != nil && w.store.admission != nil {
		defer w.store.admission.Close()
	}
	for {
		select {
		case request := <-w.queue:
			w.persistAvailable(request)
		case <-w.stop:
			for {
				select {
				case request := <-w.queue:
					w.persistAvailable(request)
				default:
					return
				}
			}
		}
	}
}

func (w *AsyncWriter) setActive(bar domain.Bar, operation string) {
	w.active.Store(&persistActivity{InstrumentID: bar.InstrumentID, Timeframe: bar.Timeframe, OpenTimeMS: bar.OpenTime.UnixMilli(), Operation: operation, StartedAtMS: time.Now().UTC().UnixMilli()})
}

func (w *AsyncWriter) persistAvailable(first persistRequest) {
	w.activeSinceMS.Store(first.queuedAt.UnixMilli())
	defer w.activeSinceMS.Store(0)
	defer w.active.Store(nil)
	if w.store.admission != nil || w.batchFn == nil || len(w.queue) == 0 {
		w.persist(first)
		return
	}
	var requests [maxHistoryBatch]persistRequest
	requests[0] = first
	count := 1
drain:
	for count < len(requests) {
		select {
		case next := <-w.queue:
			requests[count] = next
			count++
		default:
			break drain
		}
	}
	// Preserve global queue order as well as per-file revision order.
	for i := 0; i < count; {
		w.activeSinceMS.Store(requests[i].queuedAt.UnixMilli())
		path := w.store.dayPath(requests[i].bar.InstrumentID, requests[i].bar.Timeframe, requests[i].bar.OpenTime)
		j := i + 1
		for j < count && w.store.dayPath(requests[j].bar.InstrumentID, requests[j].bar.Timeframe, requests[j].bar.OpenTime) == path {
			j++
		}
		if j-i == 1 {
			w.persist(requests[i])
		} else {
			var bars [maxHistoryBatch]domain.Bar
			for k := i; k < j; k++ {
				bars[k-i] = requests[k].bar
			}
			w.persistBatch(bars[:j-i])
		}
		i = j
	}
}

func (w *AsyncWriter) persistBatch(bars []domain.Bar) {
	w.setActive(bars[0], "batch_write")
	delay := 100 * time.Millisecond
	for {
		if err := w.batchFn(bars); err != nil {
			if errors.Is(err, ErrHistoryExpired) && w.store.writeExpired(bars[0], time.Now()) {
				for _, bar := range bars {
					w.store.releaseQueuedBar(bar)
				}
				w.expired.Add(uint64(len(bars)))
				return
			}
			w.recordWriteError(err)
			time.Sleep(delay)
			delay = min(delay*2, time.Second)
			continue
		}
		// All records in this batch belong to one file.
		w.store.refreshDiskFingerprint(bars[len(bars)-1])
		w.durableBatches.Add(1)
		w.batchedRecords.Add(uint64(len(bars)))
		for _, bar := range bars {
			w.store.releaseQueuedBar(bar)
		}
		w.recordWriteSuccess(uint64(len(bars)))
		return
	}
}

func (w *AsyncWriter) persist(request persistRequest) {
	operation := "primary_write"
	if w.store.admission != nil {
		operation = "journal_replay"
	}
	w.setActive(request.bar, operation)
	delay := 100 * time.Millisecond
	for {
		var err error
		if w.store.admission != nil {
			start := w.store.persistStages[stageReplay].begin()
			err = w.store.replayLiveAdmission(request.bar)
			w.store.persistStages[stageReplay].end(start)
		} else {
			err = w.writeFn(request.bar)
		}
		if err != nil {
			if w.store.admission == nil && errors.Is(err, ErrHistoryExpired) && w.store.writeExpired(request.bar, time.Now()) {
				w.store.releaseQueuedBar(request.bar)
				w.expired.Add(1)
				return
			}
			w.recordWriteError(err)
			time.Sleep(delay)
			delay = min(delay*2, time.Second)
			continue
		}
		w.store.refreshDiskFingerprint(request.bar)
		w.store.releaseQueuedBar(request.bar)
		w.recordWriteSuccess(1)
		return
	}
}

func (w *AsyncWriter) recordAdmissionError(err error) error {
	w.admissionRejected.Add(1)
	w.errors.Add(1)
	w.errMu.Lock()
	w.admissionError = err.Error()
	w.errMu.Unlock()
	return err
}

func (w *AsyncWriter) recordWriteSuccess(count uint64) {
	w.writes.Add(count)
	w.lastFlushAtMS.Store(time.Now().UTC().UnixMilli())
	w.errMu.Lock()
	w.lastError = ""
	w.errMu.Unlock()
}

func (w *AsyncWriter) recordWriteError(err error) {
	w.writeRetries.Add(1)
	w.errors.Add(1)
	w.errMu.Lock()
	w.lastError = err.Error()
	w.errMu.Unlock()
}

func (w *AsyncWriter) Flush(ctx context.Context) error {
	if w == nil {
		return nil
	}
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	for {
		stats := w.Stats()
		if stats.Pending == 0 && stats.Queued == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// beginClose never waits for a full queue or a stalled disk. A producer that
// already passed the admission check retains its place and can finish sending
// once persistence recovers. Only then may the worker drain and exit.
func (w *AsyncWriter) beginClose() {
	w.stopOnce.Do(func() {
		close(w.closing)
		go func() {
			w.submitMu.Lock()
			close(w.stop)
			w.submitMu.Unlock()
		}()
	})
}

func (w *AsyncWriter) Close(ctx context.Context) error {
	if w == nil {
		return nil
	}
	w.beginClose()

	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *AsyncWriter) Stats() PersistenceStats {
	if w == nil {
		return PersistenceStats{}
	}
	enqueued := w.enqueued.Load()
	writes := w.writes.Load()
	expired := w.expired.Load()
	pending := uint64(0)
	if enqueued > writes+expired {
		pending = enqueued - writes - expired
	}
	lastQueued := w.lastQueuedAtMS.Load()
	lastFlush := w.lastFlushAtMS.Load()
	flushLag, oldestAge := int64(0), int64(0)
	if pending > 0 {
		nowMS := time.Now().UTC().UnixMilli()
		// Do not count an idle interval before the current work as a
		// persistence outage. The active request captures stalled batches.
		start := w.activeSinceMS.Load()
		if start == 0 {
			start = lastQueued
		}
		if start > 0 {
			oldestAge = max(0, nowMS-start)
		}
		progress := max(lastFlush, start)
		if progress > 0 {
			flushLag = max(0, nowMS-progress)
		}
	}
	w.errMu.RLock()
	lastError := w.lastError
	// A successful primary replay cannot clear an independent-device
	// admission failure. Only successful admission clears that condition.
	if lastError == "" {
		lastError = w.admissionError
	}
	w.errMu.RUnlock()
	return PersistenceStats{
		Queued:               len(w.queue),
		Capacity:             cap(w.queue),
		Pending:              pending,
		Enqueued:             enqueued,
		Writes:               writes,
		Expired:              expired,
		DurableBatches:       w.durableBatches.Load(),
		BatchedRecords:       w.batchedRecords.Load(),
		Errors:               w.errors.Load(),
		LastQueuedAtMS:       lastQueued,
		LastFlushAtMS:        lastFlush,
		FlushLagMS:           flushLag,
		OldestPendingAgeMS:   oldestAge,
		LastError:            lastError,
		IndependentAdmission: w.store != nil && w.store.admission != nil,
		Active:               w.active.Load(),
		AdmissionRejected:    w.admissionRejected.Load(),
		WriteRetries:         w.writeRetries.Load(),
	}
}
