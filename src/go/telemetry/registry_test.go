package telemetry

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistryCounterAccumulatesAndResets(t *testing.T) {
	reg := NewRegistry()
	attrs := Attrs{"symbol": "AAPL"}

	reg.AddCounter("grodt.orders.placed", attrs, 1)
	reg.AddCounter("grodt.orders.placed", attrs, 2)
	reg.AddCounter("grodt.orders.placed", Attrs{"symbol": "COIN"}, 5)

	now := time.Now()
	points, _ := reg.Snapshot(now)
	require.Len(t, points, 2)

	byKey := map[string]float64{}
	for _, p := range points {
		assert.Equal(t, KindCounter, p.Kind)
		assert.Equal(t, now, p.RecordedAt)
		byKey[p.Attrs["symbol"]] = p.Value
	}
	assert.Equal(t, float64(3), byKey["AAPL"])
	assert.Equal(t, float64(5), byKey["COIN"])

	// Counters reset after snapshot.
	points, _ = reg.Snapshot(time.Now())
	assert.Empty(t, points)
}

func TestRegistryGaugeKeepsLatestValue(t *testing.T) {
	reg := NewRegistry()

	reg.SetGauge("grodt.heartbeat.uptime", Attrs{}, 10)
	reg.SetGauge("grodt.heartbeat.uptime", Attrs{}, 42)

	points, _ := reg.Snapshot(time.Now())
	require.Len(t, points, 1)
	assert.Equal(t, KindGauge, points[0].Kind)
	assert.Equal(t, float64(42), points[0].Value)

	// Gauges persist across snapshots with their latest value.
	points, _ = reg.Snapshot(time.Now())
	require.Len(t, points, 1)
	assert.Equal(t, float64(42), points[0].Value)
}

func TestRegistryConcurrentAddLosesNothing(t *testing.T) {
	reg := NewRegistry()
	attrs := Attrs{"environment": "live"}

	const goroutines = 16
	const perGoroutine = 1000

	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perGoroutine; j++ {
				reg.AddCounter("grodt.candles.processed", attrs, 1)
			}
		}()
	}
	wg.Wait()

	points, _ := reg.Snapshot(time.Now())
	require.Len(t, points, 1)
	assert.Equal(t, float64(goroutines*perGoroutine), points[0].Value)
}

func TestRegistryHeartbeatLatestWins(t *testing.T) {
	reg := NewRegistry()
	early := time.Now().Add(-time.Minute)
	late := time.Now()

	reg.RecordHeartbeatAt("python-client", "py-cc-01", "OptionsStrategyBasic", late)
	reg.RecordHeartbeatAt("python-client", "py-cc-01", "OptionsStrategyBasic", early)

	_, hbs := reg.Snapshot(time.Now())
	require.Len(t, hbs, 1)
	assert.Equal(t, late, hbs[0].LastSeen)
	assert.Equal(t, "py-cc-01", hbs[0].ClientID)

	// Heartbeats drain on snapshot.
	_, hbs = reg.Snapshot(time.Now())
	assert.Empty(t, hbs)
}

func TestRegistryMaxSeriesGuard(t *testing.T) {
	reg := NewRegistry()
	reg.maxSeries = 2

	reg.AddCounter("m", Attrs{"k": "a"}, 1)
	reg.AddCounter("m", Attrs{"k": "b"}, 1)
	reg.AddCounter("m", Attrs{"k": "c"}, 1) // dropped
	reg.AddCounter("m", Attrs{"k": "a"}, 1) // existing series still accumulates

	points, _ := reg.Snapshot(time.Now())

	var dropped, seriesA float64
	seriesCount := 0
	for _, p := range points {
		switch {
		case p.Name == MetricDroppedSeries:
			dropped = p.Value
		case p.Attrs["k"] == "a":
			seriesA = p.Value
			seriesCount++
		default:
			seriesCount++
		}
	}
	assert.Equal(t, float64(1), dropped, "one new series should have been dropped")
	assert.Equal(t, float64(2), seriesA)
	assert.Equal(t, 2, seriesCount)
}

func TestRegistryRestoreReaccumulates(t *testing.T) {
	reg := NewRegistry()
	reg.AddCounter("m", Attrs{}, 3)
	points, hbs := reg.Snapshot(time.Now())

	// Simulate failed flush: restore, then new recording arrives.
	reg.Restore(points, hbs)
	reg.AddCounter("m", Attrs{}, 2)

	points, _ = reg.Snapshot(time.Now())
	require.Len(t, points, 1)
	assert.Equal(t, float64(5), points[0].Value)
}

func TestCounterRecordingNeverBlocksWithoutStore(t *testing.T) {
	// Bind against a bare registry (no store, no flusher) — recording must
	// work and return instantly; nil instruments must be safe no-ops.
	Bind(NewRegistry())
	OrdersPlaced.Add(context.Background(), 1, PlaygroundAttrs("live", "margin", "py-cc-01"))

	var nilCounter *Counter
	nilCounter.Add(context.Background(), 1) // must not panic

	var nilGauge *Gauge
	nilGauge.Record(context.Background(), 1.0) // must not panic
}
