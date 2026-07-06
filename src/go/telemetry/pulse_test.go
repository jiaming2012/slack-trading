package telemetry

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePulseFlusher counts FlushOnce calls and lets tests fail flushes.
type fakePulseFlusher struct {
	mu    sync.Mutex
	calls int
	fail  bool
}

func (f *fakePulseFlusher) FlushOnce(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return !f.fail
}

func (f *fakePulseFlusher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakePulseFlusher) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

// fakeClock feeds Pulse's injectable after(). Each after() call receives the
// next channel from the queue; tests fire them explicitly.
type fakeClock struct {
	mu    sync.Mutex
	waits []chan time.Time
	woke  chan struct{}
}

func newFakeClock() *fakeClock {
	return &fakeClock{woke: make(chan struct{}, 64)}
}

func (c *fakeClock) after(time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.waits = append(c.waits, ch)
	c.woke <- struct{}{}
	return ch
}

// fireNext waits for Pulse to be parked in an after() and releases it.
func (c *fakeClock) fireNext(t *testing.T) {
	t.Helper()
	select {
	case <-c.woke:
	case <-time.After(2 * time.Second):
		t.Fatal("pulse never armed its timer")
	}
	c.mu.Lock()
	ch := c.waits[0]
	c.waits = c.waits[1:]
	c.mu.Unlock()
	ch <- time.Now()
}

// pulseHarness: real Registry wired to a Pulse with fakes — the tests drive
// registry writes and observe only through Subscribe (the module interface).
func pulseHarness(t *testing.T) (*Registry, *Pulse, *fakePulseFlusher, *fakeClock, <-chan PulseEvent, context.CancelFunc) {
	t.Helper()
	flusher := &fakePulseFlusher{}
	clock := newFakeClock()
	pulse := NewPulse(flusher)
	pulse.after = clock.after

	reg := NewRegistry()
	reg.SetWriteHook(pulse.Observe)

	ctx, cancel := context.WithCancel(context.Background())
	sub := pulse.Subscribe(ctx)
	go pulse.Run(ctx)
	t.Cleanup(cancel)
	return reg, pulse, flusher, clock, sub, cancel
}

func collectTopics(t *testing.T, sub <-chan PulseEvent, n int) map[PulseTopic]int {
	t.Helper()
	got := map[PulseTopic]int{}
	for i := 0; i < n; i++ {
		select {
		case ev := <-sub:
			got[ev.Topic]++
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for event %d/%d (got %v)", i+1, n, got)
		}
	}
	return got
}

func assertNoEvent(t *testing.T, sub <-chan PulseEvent) {
	t.Helper()
	select {
	case ev := <-sub:
		t.Fatalf("unexpected event %q", ev.Topic)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestPulseFillFlushesThenPushes(t *testing.T) {
	reg, _, flusher, clock, sub, _ := pulseHarness(t)

	reg.AddCounter(MetricOrdersFilled, PlaygroundAttrs("live", "margin", "py-cc-01"), 1)
	clock.fireNext(t) // debounce elapses

	got := collectTopics(t, sub, 2) // orders + fleet
	assert.Equal(t, 1, got[TopicOrders])
	assert.Equal(t, 1, got[TopicFleet])
	assert.Equal(t, 1, flusher.callCount(), "the push must be preceded by exactly one flush")
}

func TestPulseBurstCoalesces(t *testing.T) {
	reg, _, flusher, clock, sub, _ := pulseHarness(t)

	// Spec scenario: ten fills inside one debounce window.
	for i := 0; i < 10; i++ {
		reg.AddCounter(MetricOrdersFilled, Attrs{}, 1)
	}
	clock.fireNext(t)

	got := collectTopics(t, sub, 2)
	assert.Equal(t, 1, got[TopicOrders], "at most one event per topic")
	assert.Equal(t, 1, got[TopicFleet])
	assert.Equal(t, 1, flusher.callCount(), "exactly one immediate flush for the burst")
	assertNoEvent(t, sub)
}

func TestPulseUninterestingWritesStaySilent(t *testing.T) {
	reg, _, flusher, _, sub, _ := pulseHarness(t)

	reg.SetGauge(MetricUptimeSeconds, Attrs{}, 42)
	reg.AddCounter(MetricErrorsLogged, Attrs{}, 1)

	assertNoEvent(t, sub)
	assert.Equal(t, 0, flusher.callCount(), "uninteresting writes ride the periodic flush")
}

func TestPulseFailedFlushDeliversNothingThenRetries(t *testing.T) {
	reg, _, flusher, clock, sub, _ := pulseHarness(t)
	flusher.setFail(true)

	reg.RecordHeartbeat("python-client", "py-cc-01", "OptionsStrategyBasic")
	clock.fireNext(t) // debounce → flush fails
	assertNoEvent(t, sub)

	// Backoff elapses, flush heals: the retried topic is delivered.
	flusher.setFail(false)
	clock.fireNext(t) // backoff timer
	clock.fireNext(t) // re-armed debounce

	got := collectTopics(t, sub, 1)
	assert.Equal(t, 1, got[TopicFleet])
	assert.Equal(t, 2, flusher.callCount())
}

func TestPulseSlowSubscriberNeverBlocksRecording(t *testing.T) {
	reg, _, _, clock, _, _ := pulseHarness(t) // subscriber never drained

	done := make(chan struct{})
	go func() {
		// Far more events than the subscriber buffer holds.
		for i := 0; i < subscriberBuffer*4; i++ {
			reg.AddCounter(MetricOrdersFilled, Attrs{}, 1)
			clock.fireNext(t)
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("recording/delivery blocked on a slow subscriber")
	}
}

func TestPulseSubscribeChannelClosesOnCancel(t *testing.T) {
	pulse := NewPulse(&fakePulseFlusher{})
	ctx, cancel := context.WithCancel(context.Background())
	sub := pulse.Subscribe(ctx)
	cancel()

	select {
	case _, open := <-sub:
		require.False(t, open, "channel must close when the subscriber context ends")
	case <-time.After(2 * time.Second):
		t.Fatal("channel did not close on cancel")
	}
}
