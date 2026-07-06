package ops

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/jiaming2012/slack-trading/src/go/telemetry"
)

// setupSeededStore boots an ephemeral Postgres, then records a realistic
// morning through the real registry -> flusher -> store pipeline: two
// strategies heartbeating, orders, signals, and candles with full labels.
func setupSeededStore(t *testing.T) *telemetry.Store {
	t.Helper()
	ctx := context.Background()

	req := testcontainers.ContainerRequest{
		Image:        "postgres:13",
		ExposedPorts: []string{"5432/tcp"},
		Tmpfs:        map[string]string{"/var/lib/postgresql/data": "rw"},
		Env: map[string]string{
			"POSTGRES_USER":     "test",
			"POSTGRES_PASSWORD": "test",
			"POSTGRES_DB":       "ops_test",
		},
		WaitingFor: wait.ForAll(
			wait.ForLog("database system is ready to accept connections"),
			wait.ForListeningPort("5432/tcp").WithStartupTimeout(60*time.Second),
		),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
	require.NoError(t, err)
	testcontainers.CleanupContainer(t, container)

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)

	store, err := telemetry.NewStore(ctx, fmt.Sprintf("host=%s port=%s user=test password=test dbname=ops_test sslmode=disable", host, port.Port()))
	require.NoError(t, err)
	t.Cleanup(store.Close)

	reg := telemetry.NewRegistry()
	flusher := telemetry.NewFlusher(reg, store)

	cc := telemetry.Attrs{"environment": "live", "account_type": "margin", "client_id": "py-cc-01"}
	mr := telemetry.Attrs{"environment": "live", "account_type": "margin", "client_id": "py-mr-01"}

	reg.RecordHeartbeat("python-client", "py-cc-01", "OptionsStrategyBasic")
	reg.RecordHeartbeat("python-client", "py-mr-01", "MeanReversionStrategy")
	reg.RecordHeartbeat("datasource:polygon", "", "")
	reg.RecordHeartbeat("go-server", "", "")

	reg.AddCounter(telemetry.MetricOrdersPlaced, cc, 3)
	reg.AddCounter(telemetry.MetricOrdersFilled, cc, 2)
	reg.AddCounter(telemetry.MetricOrdersPlaced, mr, 2)
	reg.AddCounter(telemetry.MetricOrdersFilled, mr, 1)
	reg.AddCounter(telemetry.MetricOrdersRejected, mr, 1)

	reg.AddCounter(telemetry.MetricSignalsGenerated, telemetry.Attrs{"client_id": "py-cc-01", "signal_type": "covered_call", "symbol": "AAPL"}, 5)
	reg.AddCounter(telemetry.MetricSignalsGenerated, telemetry.Attrs{"client_id": "py-mr-01", "signal_type": "mean_reversion", "symbol": "COIN"}, 2)

	reg.AddCounter(telemetry.MetricCandlesProcessed, mergeAttrs(cc, "symbol", "AAPL"), 60)
	reg.AddCounter(telemetry.MetricCandlesProcessed, mergeAttrs(cc, "symbol", "NVDA"), 55)
	reg.AddCounter(telemetry.MetricCandlesProcessed, mergeAttrs(mr, "symbol", "COIN"), 58)

	require.True(t, flusher.FlushOnce(ctx))
	return store
}

func mustQuery(qs string) url.Values {
	q, err := url.ParseQuery(qs)
	if err != nil {
		panic(err)
	}
	return q
}

func mergeAttrs(base telemetry.Attrs, k, v string) telemetry.Attrs {
	out := telemetry.Attrs{k: v}
	for bk, bv := range base {
		out[bk] = bv
	}
	return out
}

func TestPostgresReaderAssemblesFleet(t *testing.T) {
	store := setupSeededStore(t)
	reader := NewPostgresReader(store, nil, time.Now().Add(-time.Hour))

	snap, err := reader.Fleet(context.Background(), ParseScope(mustQuery("window=1h")))
	require.NoError(t, err)
	require.Len(t, snap.Rows, 2, "only python-client heartbeats become fleet rows")

	byClient := map[string]StrategyRow{}
	for _, r := range snap.Rows {
		byClient[r.ClientID] = r
	}

	cc := byClient["py-cc-01"]
	assert.Equal(t, "OptionsStrategyBasic", cc.Strategy)
	assert.Equal(t, "covered_call", cc.Type)
	assert.Equal(t, []string{"AAPL", "NVDA"}, cc.Symbols)
	assert.Equal(t, 2, cc.Filled)
	assert.Equal(t, 5, cc.Signals)
	assert.Equal(t, 0, cc.Rejects)
	assert.Less(t, cc.HeartbeatAge, time.Minute)
	assert.InDelta(t, (60.0+55.0)/5, cc.CandlesPerMin, 0.01)

	mr := byClient["py-mr-01"]
	assert.Equal(t, "mean_reversion", mr.Type)
	assert.Equal(t, 1, mr.Filled)
	assert.Equal(t, 1, mr.Rejects)
}

func TestPostgresReaderScopesPanels(t *testing.T) {
	store := setupSeededStore(t)
	reader := NewPostgresReader(store, nil, time.Now())
	ctx := context.Background()

	// Symbol filter AAPL resolves (via the fleet) to py-cc-01 only.
	scope := ParseScope(mustQuery("symbols=AAPL&window=1h"))

	signals, err := reader.SignalCounts(ctx, scope)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Equal(t, "covered_call", signals[0].Type)
	assert.Equal(t, 5, signals[0].Count)

	candles, err := reader.CandleStats(ctx, scope)
	require.NoError(t, err)
	symbols := map[string]bool{}
	for _, c := range candles {
		symbols[c.Symbol] = true
	}
	assert.True(t, symbols["AAPL"])
	assert.False(t, symbols["COIN"], "COIN belongs to the out-of-scope strategy")

	series, err := reader.OrderSeries(ctx, scope)
	require.NoError(t, err)
	require.NotEmpty(t, series.Times)
	assert.Equal(t, 3, series.Placed[len(series.Placed)-1], "cumulative placed for py-cc-01 only")
	assert.Equal(t, 2, series.Filled[len(series.Filled)-1])
}

func TestPostgresReaderUnscopedSeriesAndInfra(t *testing.T) {
	store := setupSeededStore(t)
	reader := NewPostgresReader(store, nil, time.Now().Add(-90*time.Minute))
	ctx := context.Background()

	series, err := reader.OrderSeries(ctx, ParseScope(mustQuery("")))
	require.NoError(t, err)
	assert.Equal(t, 5, series.Placed[len(series.Placed)-1])
	assert.Equal(t, 3, series.Filled[len(series.Filled)-1])

	infra, err := reader.Infra(ctx)
	require.NoError(t, err)
	assert.Equal(t, "polygon", infra.DatasourceName)
	assert.Less(t, infra.DatasourceAge, time.Minute)
	assert.GreaterOrEqual(t, infra.ServerUptime, 90*time.Minute)
	assert.InDelta(t, (60.0+55.0+58.0)/5, infra.IngestPerMin, 0.01)
}
