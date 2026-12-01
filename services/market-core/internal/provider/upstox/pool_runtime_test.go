package upstox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

type poolTestConn struct {
	writes chan SubscriptionRequest
	reads  chan frameResult
	closed chan struct{}
	once   sync.Once
}

func (c *poolTestConn) WriteBinary(ctx context.Context, payload []byte) error {
	var request SubscriptionRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		return err
	}
	select {
	case c.writes <- request:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return io.EOF
	}
}

func (c *poolTestConn) ReadBinary(ctx context.Context) ([]byte, error) {
	select {
	case result := <-c.reads:
		return result.payload, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closed:
		return nil, io.EOF
	}
}

func (c *poolTestConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

type poolTestDialer struct {
	opened chan *poolTestConn
}

func (d poolTestDialer) Dial(ctx context.Context, _ string) (BinaryConnection, error) {
	c := &poolTestConn{
		writes: make(chan SubscriptionRequest, 16),
		reads:  make(chan frameResult, 16),
		closed: make(chan struct{}),
	}
	select {
	case d.opened <- c:
		return c, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type poolTestDecoder struct {
	calls atomic.Uint64
}

func (d *poolTestDecoder) Decode(payload []byte) (DecodedEnvelope, error) {
	d.calls.Add(1)
	var frame DecodedEnvelope
	err := json.Unmarshal(payload, &frame)
	return frame, err
}

type poolTestRecovery struct {
	requests chan RecoveryRequest
}

func (r poolTestRecovery) Recover(ctx context.Context, request RecoveryRequest) error {
	select {
	case r.requests <- request:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func poolReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pool event")
		var zero T
		return zero
	}
}

func poolWait(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for pool state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func poolAssertOpen(t *testing.T, c *poolTestConn) {
	t.Helper()
	select {
	case <-c.closed:
		t.Fatal("healthy socket was closed")
	default:
	}
}

func poolAssertSubscription(t *testing.T, c *poolTestConn, key string, mode SubscriptionMode, method SubscriptionMethod) {
	t.Helper()
	request := poolReceive(t, c.writes)
	if request.Method != method || request.Data.Mode != mode || len(request.Data.InstrumentKeys) != 1 || request.Data.InstrumentKeys[0] != key {
		t.Fatalf("unexpected subscription: %+v", request)
	}
}

func TestPoolRunnerScaleReconnectReleaseAndSharedDelivery(t *testing.T) {
	const a = "NSE_INDEX|A"
	const b = "NSE_INDEX|B"
	registry := symbol.NewRegistry()
	for _, item := range []struct{ id, key string }{{"NSE:A", a}, {"NSE:B", b}} {
		if err := registry.Register(symbol.Instrument{
			ID: item.id, Symbol: item.id, Name: item.id, AssetClass: "INDEX", Exchange: "NSE", Currency: "INR", Timezone: "Asia/Kolkata",
		}); err != nil {
			t.Fatal(err)
		}
		if err := registry.RegisterProvider(symbol.ProviderInstrument{
			Provider: ProviderName, InstrumentID: item.id, ProviderKey: item.key,
		}); err != nil {
			t.Fatal(err)
		}
	}
	normalizer, err := NewNormalizer(registry)
	if err != nil {
		t.Fatal(err)
	}
	var current atomic.Pointer[SharedSubscriptionDemand]
	current.Store(&SharedSubscriptionDemand{Production: map[string]SubscriptionMode{a: ModeLTPC}})
	updates := make(chan struct{}, 1)
	opened := make(chan *poolTestConn, 8)
	ticks := make(chan domain.Tick, 8)
	frames := make(chan DecodedEnvelope, 8)
	recoveries := make(chan RecoveryRequest, 8)
	var sequence atomic.Uint64
	decoder := &poolTestDecoder{}
	pool := &PoolRunner{
		Policy:     PoolPolicy{MaxConnections: 2, KeysPerConnection: 1},
		Recovery:   poolTestRecovery{requests: recoveries},
		MinBackoff: 10 * time.Millisecond,
		MaxBackoff: 20 * time.Millisecond,
		Wire: &WireClient{
			Authorizer:    fakeAuthorizer{uri: "wss://feed.example.test/one-time"},
			Dialer:        poolTestDialer{opened: opened},
			Decoder:       decoder,
			Normalizer:    normalizer,
			NextSequence:  func() uint64 { return sequence.Add(1) },
			SharedDemand:  func() SharedSubscriptionDemand { return *current.Load() },
			DemandUpdates: updates,
			OnEnvelope:    func(frame DecodedEnvelope) { frames <- frame },
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		finished <- pool.Run(ctx, "fixture", SubscriptionRequest{GUID: "pool-test"}, func(tick domain.Tick) error {
			ticks <- tick
			return nil
		})
	}()
	primary := poolReceive(t, opened)
	poolAssertSubscription(t, primary, a, ModeLTPC, MethodSubscribe)
	poolWait(t, func() bool { return pool.Snapshot()["active_connections"] == 1 })
	select {
	case <-opened:
		t.Fatal("opened an unnecessary secondary socket")
	default:
	}

	current.Store(&SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{a: ModeLTPC, b: ModeLTPC},
		Research:   map[string]SubscriptionMode{b: ModeFull},
	})
	updates <- struct{}{}
	secondary := poolReceive(t, opened)
	poolAssertSubscription(t, secondary, b, ModeFull, MethodSubscribe)
	poolWait(t, func() bool {
		return pool.Snapshot()["active_connections"] == 2 && pool.Snapshot()["subscriptions"] == 2
	})
	poolAssertOpen(t, primary)

	// A stale cross-slot key must not be decoded twice or delivered twice.
	// Both strategy consumers get the owned frame, not a second feed.
	send := func(c *poolTestConn, keys ...string) {
		t.Helper()
		frame := DecodedEnvelope{Type: "live_feed", CurrentTS: "1740729566039", Feeds: make(map[string]Feed)}
		for _, key := range keys {
			frame.Feeds[key] = Feed{LTPC: &LTPC{LTP: 219.3, LTT: "1740729552723"}}
		}
		payload, err := json.Marshal(frame)
		if err != nil {
			t.Fatal(err)
		}
		c.reads <- frameResult{payload: payload}
	}
	send(primary, a, b)
	if tick := poolReceive(t, ticks); tick.InstrumentID != "NSE:A" || tick.Sequence != 1 {
		t.Fatalf("unexpected primary tick: %+v", tick)
	}
	if frame := poolReceive(t, frames); len(frame.Feeds) != 1 || frame.Feeds[a].LTPC == nil {
		t.Fatalf("unexpected primary fanout: %+v", frame)
	}
	send(secondary, b)
	if tick := poolReceive(t, ticks); tick.InstrumentID != "NSE:B" || tick.Sequence != 2 {
		t.Fatalf("unexpected secondary tick: %+v", tick)
	}
	if frame := poolReceive(t, frames); len(frame.Feeds) != 1 || frame.Feeds[b].LTPC == nil {
		t.Fatalf("unexpected secondary fanout: %+v", frame)
	}
	if decoder.calls.Load() != 2 {
		t.Fatalf("expected one decode per frame, got %d", decoder.calls.Load())
	}

	secondary.reads <- frameResult{err: io.EOF}
	poolReceive(t, secondary.closed)
	recovery := poolReceive(t, recoveries)
	if len(recovery.InstrumentKeys) != 1 || recovery.InstrumentKeys[0] != b {
		t.Fatalf("recovery was not scoped to the failed slot: %+v", recovery)
	}
	replacement := poolReceive(t, opened)
	poolAssertSubscription(t, replacement, b, ModeFull, MethodSubscribe)
	poolAssertOpen(t, primary)
	poolWait(t, func() bool { return pool.Snapshot()["active_connections"] == 2 })

	// Removing one owner downgrades, never unsubscribes the remaining owner.
	current.Store(&SharedSubscriptionDemand{Production: map[string]SubscriptionMode{a: ModeLTPC, b: ModeLTPC}})
	updates <- struct{}{}
	poolAssertSubscription(t, replacement, b, ModeLTPC, MethodChangeMode)
	current.Store(&SharedSubscriptionDemand{Production: map[string]SubscriptionMode{a: ModeLTPC}})
	updates <- struct{}{}
	poolReceive(t, replacement.closed)
	poolWait(t, func() bool {
		snapshot := pool.Snapshot()
		return snapshot["active_connections"] == 1 && snapshot["desired_connections"] == 1 && snapshot["subscriptions"] == 1
	})
	poolAssertOpen(t, primary)
	cancel()
	if err := poolReceive(t, finished); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected shutdown: %v", err)
	}
	poolReceive(t, primary.closed)
	if pool.Snapshot()["active_connections"] != 0 {
		t.Fatal("socket leaked after shutdown")
	}
}

func BenchmarkPlanSharedPoolRotation(b *testing.B) {
	demand := SharedSubscriptionDemand{Production: make(map[string]SubscriptionMode)}
	for i := 0; i < 1600; i++ {
		demand.Production[fmt.Sprintf("key-%d", i)] = ModeLTPC
	}
	policy := PoolPolicy{MaxConnections: 2, KeysPerConnection: 1000}
	previous, err := PlanSharedPool(policy, demand, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		previous, err = PlanSharedPool(policy, demand, previous)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestPoolTransitionReservesOldModesUntilRelease(t *testing.T) {
	policy := PoolPolicy{MaxConnections: 2, KeysPerConnection: 3000}
	old := make(map[string]SubscriptionMode)
	reserved := make(map[string]uint8)
	for i := 0; i < 2100; i++ {
		key := fmt.Sprintf("key-%d", i)
		old[key] = ModeLTPC
		reserved[key] = poolModeBit(ModeLTPC)
	}
	slots := []*poolSlot{{target: SharedSubscriptionDemand{Production: old}, reserved: reserved}, {}}
	demand := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{"key-0": ModeLTPC},
		Research:   map[string]SubscriptionMode{"new": ModeFull},
	}
	desired, err := demand.Effective()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PlanSharedPool(policy, demand, nil); err != nil {
		t.Fatal(err)
	}
	if err := validatePoolCounts(policy, pendingPoolCounts(slots, desired)); err == nil {
		t.Fatal("transient mixed-mode oversubscription was not detected")
	}
	release := releasePoolTargets(slots, demand, desired)
	effective, err := release[0].Effective()
	if err != nil || len(effective) != 1 || effective["key-0"] != ModeLTPC {
		t.Fatalf("release phase modified a retained key: %v %v", effective, err)
	}
	slots[0].reserved = map[string]uint8{"key-0": poolModeBit(ModeLTPC)}
	if err := validatePoolCounts(policy, pendingPoolCounts(slots, desired)); err != nil {
		t.Fatalf("valid expansion remained blocked after release: %v", err)
	}
}
