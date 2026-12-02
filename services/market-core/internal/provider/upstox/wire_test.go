package upstox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
	"github.com/indigiti/QNext/services/market-core/internal/symbol"
)

type fakeAuthorizer struct{ uri string }

func (f fakeAuthorizer) AuthorizedURI(context.Context, string) (string, error) {
	return f.uri, nil
}

type fakeDialer struct{ connection *fakeConnection }

func (f fakeDialer) Dial(_ context.Context, uri string) (BinaryConnection, error) {
	if uri != "wss://feed.example.test/one-time" {
		return nil, errors.New("unexpected uri")
	}
	return f.connection, nil
}

type fakeConnection struct {
	writes [][]byte
	frames [][]byte
}

func (f *fakeConnection) WriteBinary(_ context.Context, payload []byte) error {
	f.writes = append(f.writes, append([]byte(nil), payload...))
	return nil
}

func (f *fakeConnection) ReadBinary(context.Context) ([]byte, error) {
	if len(f.frames) == 0 {
		return nil, io.EOF
	}
	payload := f.frames[0]
	f.frames = f.frames[1:]
	return payload, nil
}

func (f *fakeConnection) Close() error { return nil }

type fakeDecoder struct {
	envelope DecodedEnvelope
}

func (f fakeDecoder) Decode([]byte) (DecodedEnvelope, error) {
	return f.envelope, nil
}

func TestWireClientOpensAndNormalizesFrame(t *testing.T) {
	registry := symbol.NewRegistry()
	if err := registry.Register(symbol.Instrument{
		ID: "NSE:NIFTY50", Symbol: "NIFTY", Name: "Nifty 50",
		AssetClass: "INDEX", Exchange: "NSE", Currency: "INR", Timezone: "Asia/Kolkata",
	}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterProvider(symbol.ProviderInstrument{
		Provider: ProviderName, InstrumentID: "NSE:NIFTY50", ProviderKey: "NSE_INDEX|Nifty 50",
	}); err != nil {
		t.Fatal(err)
	}
	normalizer, err := NewNormalizer(registry)
	if err != nil {
		t.Fatal(err)
	}

	connection := &fakeConnection{frames: [][]byte{{1, 2, 3}}}
	sequence := uint64(0)
	client := &WireClient{
		Authorizer: fakeAuthorizer{uri: "wss://feed.example.test/one-time"},
		Dialer:     fakeDialer{connection: connection},
		Decoder: fakeDecoder{envelope: DecodedEnvelope{
			Type:      "live_feed",
			CurrentTS: "1740729566039",
			Feeds: map[string]Feed{
				"NSE_INDEX|Nifty 50": {
					LTPC: &LTPC{LTP: 219.3, LTT: "1740729552723", LTQ: "75", CP: 494.05},
				},
			},
		}},
		Normalizer: normalizer,
		NextSequence: func() uint64 {
			sequence++
			return sequence
		},
		Now: func() time.Time { return time.UnixMilli(1740729566045).UTC() },
	}

	request := SubscriptionRequest{
		GUID:   "qnext-test",
		Method: MethodSubscribe,
		Data: SubscriptionData{
			Mode:           ModeLTPC,
			InstrumentKeys: []string{"NSE_INDEX|Nifty 50"},
		},
	}

	var received []domain.Tick
	err = client.Run(context.Background(), "token", request, func(tick domain.Tick) error {
		received = append(received, tick)
		return nil
	})
	if !errors.Is(err, io.EOF) && err == nil {
		t.Fatalf("expected stream end error, got %v", err)
	}
	if len(connection.writes) != 1 {
		t.Fatalf("expected one binary subscription write, got %d", len(connection.writes))
	}
	if len(received) != 1 || received[0].InstrumentID != "NSE:NIFTY50" || received[0].Sequence != 1 {
		t.Fatalf("unexpected normalized ticks: %+v", received)
	}
}

type updateConnection struct {
	writes [][]byte
	cancel context.CancelFunc
}

func (c *updateConnection) WriteBinary(_ context.Context, payload []byte) error {
	c.writes = append(c.writes, append([]byte(nil), payload...))
	if len(c.writes) == 2 && c.cancel != nil {
		c.cancel()
	}
	return nil
}

func (c *updateConnection) ReadBinary(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c *updateConnection) Close() error { return nil }

type updateDialer struct {
	connection *updateConnection
}

func (d updateDialer) Dial(context.Context, string) (BinaryConnection, error) {
	return d.connection, nil
}

func TestWireClientAppliesLiveSubscriptionUpdates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	connection := &updateConnection{cancel: cancel}

	updates := make(chan SubscriptionRequest, 1)
	updates <- SubscriptionRequest{
		GUID:   "qnext-test",
		Method: MethodSubscribe,
		Data: SubscriptionData{
			Mode:           ModeLTPC,
			InstrumentKeys: []string{"NSE_FO|25150|CE", "NSE_FO|25150|PE"},
		},
	}

	client := &WireClient{
		Authorizer:          fakeAuthorizer{uri: "wss://feed.example.test/one-time"},
		Dialer:              updateDialer{connection: connection},
		SubscriptionUpdates: updates,
	}

	err := client.Run(ctx, "token", SubscriptionRequest{
		GUID:   "qnext-test",
		Method: MethodSubscribe,
		Data: SubscriptionData{
			Mode:           ModeLTPC,
			InstrumentKeys: []string{"NSE_INDEX|Nifty 50"},
		},
	}, func(domain.Tick) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after subscription update, got %v", err)
	}
	if len(connection.writes) != 2 {
		t.Fatalf("expected initial and live subscription writes, got %d", len(connection.writes))
	}
}

type silentConnection struct {
	closed chan struct{}
}

func (c *silentConnection) WriteBinary(context.Context, []byte) error { return nil }

func (c *silentConnection) ReadBinary(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closed:
		return nil, io.EOF
	}
}

func (c *silentConnection) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

type silentDialer struct {
	connection *silentConnection
}

func (d silentDialer) Dial(context.Context, string) (BinaryConnection, error) {
	return d.connection, nil
}

func TestWireClientTimesOutSilentFeedWhenWatchdogActive(t *testing.T) {
	connection := &silentConnection{closed: make(chan struct{})}
	client := &WireClient{
		Authorizer:        fakeAuthorizer{uri: "wss://feed.example.test/one-time"},
		Dialer:            silentDialer{connection: connection},
		InactivityTimeout: 20 * time.Millisecond,
		WatchdogInterval:  5 * time.Millisecond,
		WatchdogActive:    func(time.Time) bool { return true },
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := client.Run(ctx, "token", SubscriptionRequest{
		GUID:   "qnext-test",
		Method: MethodSubscribe,
		Data: SubscriptionData{
			Mode:           ModeLTPC,
			InstrumentKeys: []string{"NSE_INDEX|Nifty 50"},
		},
	}, func(domain.Tick) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "market feed inactive") {
		t.Fatalf("expected inactivity timeout, got %v", err)
	}
}

func TestWireClientDoesNotTimeoutSilentFeedWhenWatchdogInactive(t *testing.T) {
	connection := &silentConnection{closed: make(chan struct{})}
	client := &WireClient{
		Authorizer:        fakeAuthorizer{uri: "wss://feed.example.test/one-time"},
		Dialer:            silentDialer{connection: connection},
		InactivityTimeout: 10 * time.Millisecond,
		WatchdogInterval:  2 * time.Millisecond,
		WatchdogActive:    func(time.Time) bool { return false },
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := client.Run(ctx, "token", SubscriptionRequest{
		GUID:   "qnext-test",
		Method: MethodSubscribe,
		Data: SubscriptionData{
			Mode:           ModeLTPC,
			InstrumentKeys: []string{"NSE_INDEX|Nifty 50"},
		},
	}, func(domain.Tick) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline outside active session, got %v", err)
	}
}

type countedWireDecoder struct {
	envelope DecodedEnvelope
	calls    int
}

func (d *countedWireDecoder) Decode([]byte) (DecodedEnvelope, error) {
	d.calls++
	return d.envelope, nil
}

type countedWireDialer struct {
	connection BinaryConnection
	calls      int
}

func (d *countedWireDialer) Dial(context.Context, string) (BinaryConnection, error) {
	d.calls++
	return d.connection, nil
}

func TestWireClientSharedFeedUsesOneConnectionAndOneDecode(t *testing.T) {
	registry := symbol.NewRegistry()
	if err := registry.Register(symbol.Instrument{
		ID: "NSE:NIFTY50", Symbol: "NIFTY", Name: "Nifty 50",
		AssetClass: "INDEX", Exchange: "NSE", Currency: "INR", Timezone: "Asia/Kolkata",
	}); err != nil {
		t.Fatal(err)
	}
	const spot = "NSE_INDEX|Nifty 50"
	const researchKey = "NSE_FO|research-only"
	if err := registry.RegisterProvider(symbol.ProviderInstrument{
		Provider: ProviderName, InstrumentID: "NSE:NIFTY50", ProviderKey: spot,
	}); err != nil {
		t.Fatal(err)
	}
	normalizer, err := NewNormalizer(registry)
	if err != nil {
		t.Fatal(err)
	}
	connection := &fakeConnection{frames: [][]byte{{1}}}
	dialer := &countedWireDialer{connection: connection}
	decoder := &countedWireDecoder{envelope: DecodedEnvelope{
		Type: "live_feed", CurrentTS: "1740729566039",
		Feeds: map[string]Feed{
			spot:        {LTPC: &LTPC{LTP: 219.3, LTT: "1740729552723"}},
			researchKey: {LTPC: &LTPC{LTP: 100, LTT: "1740729552723"}},
		},
	}}
	var ticks, researchFrames int
	demand := SharedSubscriptionDemand{
		Production: map[string]SubscriptionMode{spot: ModeLTPC},
		Research:   map[string]SubscriptionMode{researchKey: ModeFull},
	}
	client := &WireClient{
		Authorizer:   fakeAuthorizer{uri: "wss://feed.example.test/one-time"},
		Dialer:       dialer,
		Decoder:      decoder,
		Normalizer:   normalizer,
		NextSequence: func() uint64 { return 1 },
		Now:          func() time.Time { return time.UnixMilli(1740729566045) },
		SharedDemand: func() SharedSubscriptionDemand { return demand },
		OnEnvelope: func(envelope DecodedEnvelope) {
			researchFrames++
			if ticks != 1 || envelope.Feeds[researchKey].LTPC == nil {
				t.Errorf("research delivery must follow production and retain research keys")
			}
		},
	}
	err = client.Run(context.Background(), "token", SubscriptionRequest{GUID: "shared"}, func(tick domain.Tick) error {
		ticks++
		if tick.InstrumentID != "NSE:NIFTY50" {
			t.Errorf("research-only key entered production: %+v", tick)
		}
		return nil
	})
	if !errors.Is(err, io.EOF) || dialer.calls != 1 || decoder.calls != 1 || ticks != 1 || researchFrames != 1 {
		t.Fatalf("shared wire: dials=%d decodes=%d ticks=%d research=%d err=%v", dialer.calls, decoder.calls, ticks, researchFrames, err)
	}
	if len(connection.writes) != 2 {
		t.Fatalf("expected two mode-tier requests on one socket, got %d", len(connection.writes))
	}
	for i, mode := range []SubscriptionMode{ModeLTPC, ModeFull} {
		var request SubscriptionRequest
		if err := json.Unmarshal(connection.writes[i], &request); err != nil || request.Data.Mode != mode {
			t.Fatalf("subscription %d: %+v %v", i, request, err)
		}
	}
}

func TestWireClientIsolatesInvalidInstrumentWithoutDroppingValidTick(t *testing.T) {
	normalizer, err := NewNormalizer(testNiftyRegistry(t))
	if err != nil {
		t.Fatal(err)
	}
	envelope := DecodedEnvelope{
		Type:      "live_feed",
		CurrentTS: "1740729566039",
		Feeds: map[string]Feed{
			"AAA_UNKNOWN":        {LTPC: &LTPC{LTP: 12, LTT: "1740729552723"}},
			"NSE_INDEX|Nifty 50": {LTPC: &LTPC{LTP: 219.3, LTT: "1740729552723", LTQ: "75"}},
		},
	}
	health := &WireHealth{}
	sequence := uint64(0)
	research := 0
	client := &WireClient{
		Decoder:    fakeDecoder{envelope: envelope},
		Normalizer: normalizer,
		NextSequence: func() uint64 {
			sequence++
			return sequence
		},
		Now:        func() time.Time { return time.UnixMilli(1740729566045).UTC() },
		OnEnvelope: func(DecodedEnvelope) { research++ },
		Health:     health,
	}
	var received []domain.Tick
	sink := func(tick domain.Tick) error {
		received = append(received, tick)
		return nil
	}
	if err := client.deliverFrame([]byte{1}, sink); err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 || received[0].InstrumentID != "NSE:NIFTY50" || research != 1 {
		t.Fatalf("valid tick or research lost: ticks=%+v research=%d", received, research)
	}
	if health.rejectedNormalization.Load() != 1 || !strings.Contains(health.normalizationError(), "AAA_UNKNOWN") {
		t.Fatalf("missing rejection evidence: %+v", health.Snapshot())
	}
	// Envelope-level timestamp validation must remain strict.
	envelope.CurrentTS = "0"
	client.Decoder = fakeDecoder{envelope: envelope}
	if err := client.deliverFrame([]byte{2}, sink); err == nil {
		t.Fatal("invalid envelope timestamp accepted")
	}
	if len(received) != 1 || research != 1 {
		t.Fatal("invalid envelope reached consumers")
	}
}
