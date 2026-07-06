package telemetry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// setupTelemetryStore spins up an ephemeral PostgreSQL container and returns
// a migrated Store. The container is auto-terminated on test cleanup.
func setupTelemetryStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()

	const (
		user   = "test"
		pass   = "test"
		dbName = "telemetry_test"
	)

	req := testcontainers.ContainerRequest{
		Image:        "postgres:13",
		ExposedPorts: []string{"5432/tcp"},
		Tmpfs:        map[string]string{"/var/lib/postgresql/data": "rw"},
		Env: map[string]string{
			"POSTGRES_USER":     user,
			"POSTGRES_PASSWORD": pass,
			"POSTGRES_DB":       dbName,
		},
		WaitingFor: wait.ForAll(
			wait.ForLog("database system is ready to accept connections"),
			wait.ForListeningPort("5432/tcp").WithStartupTimeout(60*time.Second),
		),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	require.NoError(t, err)
	testcontainers.CleanupContainer(t, container)

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)

	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable", host, port.Port(), user, pass, dbName)
	store, err := NewStore(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	return store
}

func TestStoreFlushAndWindowedQueries(t *testing.T) {
	store := setupTelemetryStore(t)
	ctx := context.Background()
	reg := NewRegistry()
	flusher := NewFlusher(reg, store)

	reg.AddCounter(MetricSignalsGenerated, Attrs{"signal_type": "covered_call"}, 5)
	reg.AddCounter(MetricSignalsGenerated, Attrs{"signal_type": "mean_reversion"}, 2)
	reg.SetGauge(MetricUptimeSeconds, Attrs{"host": "test"}, 123)
	reg.RecordHeartbeat("python-client", "py-cc-01", "OptionsStrategyBasic")

	require.True(t, flusher.FlushOnce(ctx), "flush should succeed")

	// Spec: a metric recorded is a row the operator can SELECT.
	totals, err := store.WindowedTotals(ctx, MetricSignalsGenerated, 15*time.Minute, "signal_type")
	require.NoError(t, err)
	assert.Equal(t, float64(5), totals["covered_call"])
	assert.Equal(t, float64(2), totals["mean_reversion"])

	// Spec: heartbeat age is a point lookup from the heartbeats table.
	hbs, err := store.FleetHeartbeats(ctx)
	require.NoError(t, err)
	require.Len(t, hbs, 1)
	assert.Equal(t, "py-cc-01", hbs[0].ClientID)
	assert.Equal(t, "OptionsStrategyBasic", hbs[0].Strategy)
	assert.Less(t, hbs[0].Age, time.Minute)

	// Gauges surface via LatestGauges.
	gauges, err := store.LatestGauges(ctx, MetricUptimeSeconds)
	require.NoError(t, err)
	require.Len(t, gauges, 1)
	assert.Equal(t, float64(123), gauges[0].Value)

	// Windowed totals exclude points outside the window.
	old := []Point{{Name: MetricSignalsGenerated, Kind: KindCounter, Attrs: Attrs{"signal_type": "covered_call"}, Value: 100, RecordedAt: time.Now().Add(-time.Hour)}}
	require.NoError(t, store.InsertPoints(ctx, old))
	totals, err = store.WindowedTotals(ctx, MetricSignalsGenerated, 15*time.Minute, "signal_type")
	require.NoError(t, err)
	assert.Equal(t, float64(5), totals["covered_call"], "hour-old point must not count in a 15m window")
}

func TestStoreHeartbeatUpsertLatestWins(t *testing.T) {
	store := setupTelemetryStore(t)
	ctx := context.Background()

	early := time.Now().Add(-5 * time.Minute).UTC()
	late := time.Now().UTC()

	require.NoError(t, store.UpsertHeartbeats(ctx, []HeartbeatRow{{Source: "go-server", LastSeen: late}}))
	require.NoError(t, store.UpsertHeartbeats(ctx, []HeartbeatRow{{Source: "go-server", LastSeen: early}}))

	hbs, err := store.FleetHeartbeats(ctx)
	require.NoError(t, err)
	require.Len(t, hbs, 1)
	assert.WithinDuration(t, late, hbs[0].LastSeen, time.Second, "an older upsert must not regress last_seen")
}

func TestStoreSeriesBuckets(t *testing.T) {
	store := setupTelemetryStore(t)
	ctx := context.Background()

	now := time.Now()
	points := []Point{
		{Name: MetricOrdersPlaced, Kind: KindCounter, Attrs: Attrs{}, Value: 1, RecordedAt: now.Add(-10 * time.Minute)},
		{Name: MetricOrdersPlaced, Kind: KindCounter, Attrs: Attrs{}, Value: 2, RecordedAt: now.Add(-10 * time.Minute)},
		{Name: MetricOrdersPlaced, Kind: KindCounter, Attrs: Attrs{}, Value: 4, RecordedAt: now},
	}
	require.NoError(t, store.InsertPoints(ctx, points))

	buckets, err := store.SeriesBuckets(ctx, MetricOrdersPlaced, time.Hour, 5*time.Minute)
	require.NoError(t, err)
	require.Len(t, buckets, 2)
	assert.Equal(t, float64(3), buckets[0].Value)
	assert.Equal(t, float64(4), buckets[1].Value)
	assert.True(t, buckets[0].Start.Before(buckets[1].Start))
}

func TestStorePruneDeletesOldPointsOnly(t *testing.T) {
	store := setupTelemetryStore(t)
	ctx := context.Background()

	now := time.Now()
	var points []Point
	for i := 0; i < 7; i++ {
		points = append(points, Point{Name: "m", Kind: KindCounter, Attrs: Attrs{}, Value: 1, RecordedAt: now.Add(-31 * 24 * time.Hour)})
	}
	points = append(points, Point{Name: "m", Kind: KindCounter, Attrs: Attrs{}, Value: 1, RecordedAt: now})
	require.NoError(t, store.InsertPoints(ctx, points))

	// batchSize 3 forces multiple delete rounds.
	deleted, err := store.Prune(ctx, now.Add(-PruneRetention), 3)
	require.NoError(t, err)
	assert.Equal(t, int64(7), deleted)

	totals, err := store.WindowedTotals(ctx, "m", time.Hour, "")
	require.NoError(t, err)
	assert.Equal(t, float64(1), totals[""], "recent point must survive the prune")
}

func TestFlusherRetainsDataWhenStoreDown(t *testing.T) {
	store := setupTelemetryStore(t)
	ctx := context.Background()
	reg := NewRegistry()
	flusher := NewFlusher(reg, store)

	reg.AddCounter("m", Attrs{}, 3)
	reg.RecordHeartbeat("go-server", "", "")

	// Kill the pool to simulate an outage; recording must keep working and
	// the failed flush must restore data.
	store.pool.Close()
	reg.AddCounter("m", Attrs{}, 2) // recording during outage: no error, no block
	assert.False(t, flusher.FlushOnce(ctx), "flush against closed pool must fail")

	points, hbs := reg.Snapshot(time.Now())
	require.Len(t, points, 1)
	assert.Equal(t, float64(5), points[0].Value, "outage-time increments and restored deltas must both survive")
	require.Len(t, hbs, 1)
}
