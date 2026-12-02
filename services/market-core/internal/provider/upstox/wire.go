package upstox

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/domain"
)

type MarketFeedAuthorizer interface {
	AuthorizedURI(context.Context, string) (string, error)
}

type BinaryConnection interface {
	WriteBinary(context.Context, []byte) error
	ReadBinary(context.Context) ([]byte, error)
	Close() error
}

type BinaryDialer interface {
	Dial(context.Context, string) (BinaryConnection, error)
}

type FeedDecoder interface {
	Decode([]byte) (DecodedEnvelope, error)
}

type WireClient struct {
	Authorizer          MarketFeedAuthorizer
	Dialer              BinaryDialer
	Decoder             FeedDecoder
	Normalizer          *Normalizer
	NextSequence        func() uint64
	Now                 func() time.Time
	CaptureFrame        func([]byte) error
	SubscriptionUpdates <-chan SubscriptionRequest
	InactivityTimeout   time.Duration
	WatchdogInterval    time.Duration
	WatchdogActive      func(time.Time) bool

	// Optional shared transport hooks. The research consumer must enqueue
	// work without blocking and must not mutate the decoded envelope.
	SharedDemand  func() SharedSubscriptionDemand
	DemandUpdates <-chan struct{}
	OnEnvelope    func(DecodedEnvelope)
	Health        *WireHealth

	// Pool-only hooks. A slot owns its writer and applied state; delivery
	// is serialized across slots before normalizing or invoking consumers.
	frameMu      *sync.Mutex
	writeTimeout time.Duration
	onApplied    func(map[string]SubscriptionMode)
	onClosed     func()
}

func (c *WireClient) Open(
	ctx context.Context,
	accessToken string,
	request SubscriptionRequest,
) (BinaryConnection, error) {
	return c.openRequests(ctx, accessToken, []SubscriptionRequest{request})
}

func (c *WireClient) openRequests(ctx context.Context, accessToken string, requests []SubscriptionRequest) (BinaryConnection, error) {
	if c.Authorizer == nil || c.Dialer == nil {
		return nil, errors.New("authorizer and dialer are required")
	}

	c.Health.mark("AUTHORIZING")
	authorizeCtx := ctx
	if c.writeTimeout > 0 {
		var cancel context.CancelFunc
		authorizeCtx, cancel = context.WithTimeout(ctx, c.writeTimeout)
		defer cancel()
	}
	uri, err := c.Authorizer.AuthorizedURI(authorizeCtx, accessToken)
	if err != nil {
		c.Health.mark("AUTHORIZATION_FAILED")
		if c.Health != nil {
			c.Health.httpStatus.Store(int64(ProviderHTTPStatus(err)))
		}
		return nil, err
	}
	c.Health.mark("CONNECTING")
	connection, err := c.Dialer.Dial(ctx, uri)
	if err != nil {
		c.Health.mark("CONNECTION_FAILED")
		if c.Health != nil {
			c.Health.httpStatus.Store(int64(ProviderHTTPStatus(err)))
		}
		return nil, fmt.Errorf("dial Upstox market feed: %w", err)
	}

	c.Health.mark("SUBSCRIBING")
	for _, request := range requests {
		payload, err := request.MarshalBinary()
		if err != nil {
			_ = connection.Close()
			return nil, err
		}
		if err := c.writeBinary(ctx, connection, payload); err != nil {
			_ = connection.Close()
			c.Health.mark("SUBSCRIPTION_FAILED")
			return nil, fmt.Errorf("send Upstox subscription: %w", err)
		}
	}
	c.Health.mark("CONNECTED")
	if c.Health != nil {
		c.Health.sessions.Add(1)
		c.Health.httpStatus.Store(0)
		applied := make(map[string]SubscriptionMode)
		for _, request := range requests {
			for _, key := range request.Data.InstrumentKeys {
				applied[key] = request.Data.Mode
			}
		}
		c.Health.observeSubscriptions(applied)
	}
	return connection, nil
}

func (c *WireClient) writeBinary(ctx context.Context, connection BinaryConnection, payload []byte) error {
	if c.writeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.writeTimeout)
		defer cancel()
	}
	return connection.WriteBinary(ctx, payload)
}

func (c *WireClient) HandleFrame(payload []byte) ([]domain.Tick, error) {
	if c.Decoder == nil || c.Normalizer == nil || c.NextSequence == nil {
		return nil, errors.New("decoder, normalizer, and sequence generator are required")
	}
	envelope, err := c.Decoder.Decode(payload)
	if err != nil {
		return nil, fmt.Errorf("decode Upstox frame: %w", err)
	}
	return c.normalizeFrame(envelope)
}

func (c *WireClient) normalizeFrame(envelope DecodedEnvelope) ([]domain.Tick, error) {
	if envelope.Type == "market_info" {
		return nil, nil
	}

	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	if c.SharedDemand != nil {
		production := c.SharedDemand().Production
		return c.Normalizer.NormalizeEnvelopeForKeys(envelope, now().UTC(), c.NextSequence, func(key string) bool {
			_, selected := production[key]
			return selected
		})
	}
	return c.Normalizer.NormalizeEnvelope(envelope, now().UTC(), c.NextSequence)
}

type frameResult struct {
	payload []byte
	err     error
}

func (c *WireClient) Run(
	ctx context.Context,
	accessToken string,
	request SubscriptionRequest,
	onTick func(domain.Tick) error,
) error {
	if onTick == nil {
		return errors.New("tick sink is required")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var applied map[string]SubscriptionMode
	requests := []SubscriptionRequest{request}
	if c.SharedDemand != nil {
		var err error
		requests, applied, err = c.SharedDemand().Reconcile(request.GUID, nil)
		if err != nil {
			return err
		}
	}
	connection, err := c.openRequests(ctx, accessToken, requests)
	if err != nil {
		if c.onClosed != nil {
			c.onClosed()
		}
		return err
	}
	if c.Health != nil {
		c.Health.active.Store(true)
	}
	defer func() {
		_ = connection.Close()
		if c.Health != nil {
			c.Health.active.Store(false)
		}
		if c.onClosed != nil {
			c.onClosed()
		}
		if ctx.Err() != nil {
			c.Health.mark("STOPPED")
		} else {
			c.Health.disconnected()
		}
	}()
	if c.onApplied != nil {
		c.onApplied(applied)
	}

	reconcile := func() error {
		requests, desired, err := c.SharedDemand().Reconcile(request.GUID, applied)
		if err != nil {
			return err
		}
		for _, next := range requests {
			payload, err := next.MarshalBinary()
			if err != nil {
				return err
			}
			if err := c.writeBinary(ctx, connection, payload); err != nil {
				c.Health.mark("SUBSCRIPTION_FAILED")
				return fmt.Errorf("send shared Upstox subscription: %w", err)
			}
		}
		applied = desired
		if c.onApplied != nil {
			c.onApplied(applied)
		}
		c.Health.observeSubscriptions(desired)
		return nil
	}
	demandUpdates := c.DemandUpdates

	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	lastFrameAt := now().UTC()

	var watchdogTicker *time.Ticker
	var watchdog <-chan time.Time
	if c.InactivityTimeout > 0 {
		interval := c.WatchdogInterval
		if interval <= 0 {
			interval = c.InactivityTimeout / 4
			if interval <= 0 {
				interval = time.Second
			}
		}
		watchdogTicker = time.NewTicker(interval)
		defer watchdogTicker.Stop()
		watchdog = watchdogTicker.C
	}

	frames := make(chan frameResult, 1)
	go func() {
		for {
			payload, readErr := connection.ReadBinary(ctx)
			select {
			case frames <- frameResult{payload: payload, err: readErr}:
			case <-ctx.Done():
				return
			}
			if readErr != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case <-watchdog:
			current := now().UTC()
			active := true
			if c.WatchdogActive != nil {
				active = c.WatchdogActive(current)
			}
			if active && current.Sub(lastFrameAt) >= c.InactivityTimeout {
				return fmt.Errorf(
					"Upstox market feed inactive for %s",
					current.Sub(lastFrameAt).Round(time.Second),
				)
			}

		case _, ok := <-demandUpdates:
			if !ok {
				demandUpdates = nil
				continue
			}
			if c.SharedDemand != nil {
				if err := reconcile(); err != nil {
					return err
				}
			}

		case update, ok := <-c.SubscriptionUpdates:
			if !ok {
				c.SubscriptionUpdates = nil
				continue
			}
			if c.SharedDemand != nil {
				if err := reconcile(); err != nil {
					return err
				}
				// Explicit Full-mode reassertion is a health repair, not
				// a desired-state change. Never unsubscribe a shared key.
				if update.Method != MethodChangeMode {
					continue
				}
				var keys []string
				for _, key := range update.Data.InstrumentKeys {
					if applied[key] == update.Data.Mode {
						keys = append(keys, key)
					}
				}
				if len(keys) == 0 {
					continue
				}
				update.Data.InstrumentKeys = keys
			}
			payload, marshalErr := update.MarshalBinary()
			if marshalErr != nil {
				return fmt.Errorf("encode Upstox subscription update: %w", marshalErr)
			}
			if writeErr := c.writeBinary(ctx, connection, payload); writeErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				c.Health.mark("SUBSCRIPTION_FAILED")
				return fmt.Errorf("send Upstox subscription update: %w", writeErr)
			}

		case result := <-frames:
			lastFrameAt = now().UTC()
			if result.err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				c.Health.mark("READ_FAILED")
				return fmt.Errorf("read Upstox market frame: %w", result.err)
			}
			if err := c.deliverFrame(result.payload, onTick); err != nil {
				return err
			}
		}
	}
}

func (c *WireClient) deliverFrame(payload []byte, onTick func(domain.Tick) error) error {
	if c.frameMu != nil {
		c.frameMu.Lock()
		defer c.frameMu.Unlock()
	}
	c.Health.frame()
	if c.CaptureFrame != nil {
		if captureErr := c.CaptureFrame(payload); captureErr != nil {
			c.Health.mark("CAPTURE_FAILED")
			return fmt.Errorf("capture Upstox frame: %w", captureErr)
		}
	}
	if c.Decoder == nil || c.Normalizer == nil || c.NextSequence == nil {
		return errors.New("decoder, normalizer, and sequence generator are required")
	}
	envelope, decodeErr := c.Decoder.Decode(payload)
	if decodeErr != nil {
		c.Health.mark("DECODE_FAILED")
		return fmt.Errorf("decode Upstox frame: %w", decodeErr)
	}
	c.Health.decode()
	if c.frameMu != nil {
		// Ignore in-flight frames for keys no longer assigned to this slot.
		// Copy only when filtering is necessary; never mutate decoder maps.
		demand := c.SharedDemand()
		selected := func(key string) bool {
			_, production := demand.Production[key]
			_, research := demand.Research[key]
			return production || research
		}
		for key := range envelope.Feeds {
			if !selected(key) {
				filtered := make(map[string]Feed, len(envelope.Feeds))
				for candidate, feed := range envelope.Feeds {
					if selected(candidate) {
						filtered[candidate] = feed
					}
				}
				envelope.Feeds = filtered
				break
			}
		}
		if len(envelope.Feeds) == 0 && envelope.Type != "market_info" {
			return nil
		}
	}
	// A malformed instrument must not tear down a healthy shared socket or
	// suppress valid ticks and research updates for unrelated instruments.
	var ticks []domain.Tick
	if envelope.Type != "market_info" {
		now := time.Now
		if c.Now != nil {
			now = c.Now
		}
		var selected func(string) bool
		if c.SharedDemand != nil {
			production := c.SharedDemand().Production
			selected = func(key string) bool {
				_, ok := production[key]
				return ok
			}
		}
		var handleErr error
		ticks, handleErr = c.Normalizer.NormalizeLiveEnvelope(envelope, now().UTC(), c.NextSequence, selected, c.Health.rejectNormalization)
		if handleErr != nil {
			c.Health.mark("NORMALIZE_FAILED")
			log.Printf("Upstox envelope normalization failed: %v", handleErr)
			return handleErr
		}
	}
	for _, tick := range ticks {
		if sinkErr := onTick(tick); sinkErr != nil {
			c.Health.mark("DELIVERY_FAILED")
			return fmt.Errorf("deliver normalized tick: %w", sinkErr)
		}
		c.Health.tick()
	}
	if c.OnEnvelope != nil && envelope.Type != "market_info" {
		c.OnEnvelope(envelope)
	}
	return nil
}
