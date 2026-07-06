package telemetry

import (
	"context"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// Pulse turns interesting registry writes into "the store just changed"
// events for the live-ops dashboard. Its entire interface is Subscribe plus
// one invariant:
//
//	An event is delivered only AFTER the flush that persisted its
//	triggering data has committed.
//
// So a subscriber that re-queries on an event always sees the data that
// caused it. Everything else — which writes are interesting, burst
// coalescing, coordination with the periodic flusher, fan-out, and the
// drop-don't-block policy for slow subscribers — is implementation.
// Recording call sites do not change: Pulse observes registry writes via the
// registry's write hook.

// PulseTopic names a dashboard-facing change domain.
type PulseTopic string

const (
	TopicFleet   PulseTopic = "fleet"
	TopicOrders  PulseTopic = "orders"
	TopicSignals PulseTopic = "signals"
	TopicCandles PulseTopic = "candles"
)

// PulseEvent signals that persisted data behind Topic has changed.
type PulseEvent struct {
	Topic PulseTopic
}

const (
	// PulseDebounce is the coalescing window: a burst of writes inside it
	// becomes one flush and at most one event per topic.
	PulseDebounce = 250 * time.Millisecond

	// pulseRetryBackoff spaces retries when the immediate flush fails, so a
	// store outage does not become a hot loop.
	pulseRetryBackoff = 5 * time.Second

	// subscriberBuffer is each subscriber channel's capacity; a subscriber
	// further behind than this drops events rather than blocking delivery.
	subscriberBuffer = 16
)

// pulseFlusher is the internal seam to the flusher; *Flusher satisfies it
// and tests substitute a fake.
type pulseFlusher interface {
	FlushOnce(ctx context.Context) bool
}

// Pulse implements the flush-then-push pipeline.
type Pulse struct {
	flusher  pulseFlusher
	debounce time.Duration
	backoff  time.Duration
	after    func(time.Duration) <-chan time.Time // injectable for tests

	mu      sync.Mutex
	pending map[PulseTopic]struct{}
	subs    map[chan PulseEvent]struct{}
	wake    chan struct{}
}

func NewPulse(flusher pulseFlusher) *Pulse {
	return &Pulse{
		flusher:  flusher,
		debounce: PulseDebounce,
		backoff:  pulseRetryBackoff,
		after:    time.After,
		pending:  map[PulseTopic]struct{}{},
		subs:     map[chan PulseEvent]struct{}{},
		wake:     make(chan struct{}, 1),
	}
}

// classify maps a registry write to the topics it invalidates. Heartbeats
// arrive as the pseudo-name "heartbeat" from the registry hook.
func classify(name string) []PulseTopic {
	switch {
	case name == "heartbeat":
		return []PulseTopic{TopicFleet}
	case strings.HasPrefix(name, "grodt.orders."):
		return []PulseTopic{TopicOrders, TopicFleet}
	case strings.HasPrefix(name, "grodt.signals."):
		return []PulseTopic{TopicSignals, TopicFleet}
	case strings.HasPrefix(name, "grodt.candles."):
		return []PulseTopic{TopicCandles, TopicFleet}
	default:
		return nil
	}
}

// Observe is the registry write hook. It never blocks: it marks pending
// topics and nudges the run loop.
func (p *Pulse) Observe(name string) {
	topics := classify(name)
	if len(topics) == 0 {
		return
	}
	p.mu.Lock()
	for _, t := range topics {
		p.pending[t] = struct{}{}
	}
	p.mu.Unlock()

	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Subscribe returns a channel of events. The channel closes when ctx ends.
// A subscriber that stops draining misses events (drop-don't-block); the
// next event it does receive triggers a full re-fetch anyway, so nothing is
// lost semantically.
func (p *Pulse) Subscribe(ctx context.Context) <-chan PulseEvent {
	ch := make(chan PulseEvent, subscriberBuffer)
	p.mu.Lock()
	p.subs[ch] = struct{}{}
	p.mu.Unlock()

	go func() {
		<-ctx.Done()
		p.mu.Lock()
		delete(p.subs, ch)
		p.mu.Unlock()
		close(ch)
	}()
	return ch
}

// Run is the pipeline loop: wake → debounce window (coalesce the burst) →
// drain pending topics → immediate flush → deliver only if the flush
// committed. A failed flush requeues the topics and backs off.
func (p *Pulse) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		}

		select {
		case <-ctx.Done():
			return
		case <-p.after(p.debounce):
		}

		topics := p.drainPending()
		if len(topics) == 0 {
			continue
		}

		if !p.flusher.FlushOnce(ctx) {
			// Invariant: no delivery without a committed flush.
			p.requeue(topics)
			log.Warnf("telemetry pulse: flush failed; retrying %d topic(s) in %s", len(topics), p.backoff)
			select {
			case <-ctx.Done():
				return
			case <-p.after(p.backoff):
			}
			select {
			case p.wake <- struct{}{}:
			default:
			}
			continue
		}

		p.deliver(topics)
	}
}

func (p *Pulse) drainPending() []PulseTopic {
	p.mu.Lock()
	defer p.mu.Unlock()
	topics := make([]PulseTopic, 0, len(p.pending))
	for t := range p.pending {
		topics = append(topics, t)
	}
	p.pending = map[PulseTopic]struct{}{}
	return topics
}

func (p *Pulse) requeue(topics []PulseTopic) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range topics {
		p.pending[t] = struct{}{}
	}
}

func (p *Pulse) deliver(topics []PulseTopic) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for ch := range p.subs {
		for _, t := range topics {
			select {
			case ch <- PulseEvent{Topic: t}:
			default: // slow subscriber: drop, never block
			}
		}
	}
}
