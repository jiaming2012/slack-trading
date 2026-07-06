package telemetry

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStalenessAlertEndToEnd proves the full path the spec demands: a
// strategy records heartbeats through the registry, the flusher persists
// them, the evaluator reads the STORE and stays quiet; the strategy dies
// (heartbeats stop), the row ages past threshold, the alert fires with the
// strategy's identity; heartbeats resume and a recovery notice follows.
func TestStalenessAlertEndToEnd(t *testing.T) {
	store := setupTelemetryStore(t)
	ctx := context.Background()

	reg := NewRegistry()
	flusher := NewFlusher(reg, store)
	notifier := &fakeNotifier{}
	e := NewEvaluator(store, notifier, AlertConfig{})

	// Strategy alive: heartbeat recorded and flushed.
	reg.RecordHeartbeat("python-client", "py-cc-01", "OptionsStrategyBasic")
	require.True(t, flusher.FlushOnce(ctx))
	e.EvaluateOnce(ctx)
	assert.Empty(t, notifier.messages, "fresh heartbeat must not alert")

	// Strategy dies: no new heartbeats. Simulate the passage of time by
	// backdating the persisted row past the strategy threshold.
	backdated := time.Now().Add(-6 * time.Minute).UTC()
	_, err := store.pool.Exec(ctx, `UPDATE telemetry.heartbeats SET last_seen = $1 WHERE client_id = 'py-cc-01'`, backdated)
	require.NoError(t, err)

	e.EvaluateOnce(ctx)
	require.Len(t, notifier.messages, 1, "stale persisted heartbeat must fire exactly one alert")
	assert.Contains(t, notifier.messages[0], "OptionsStrategyBasic")
	assert.Contains(t, notifier.messages[0], "py-cc-01")

	// Within the re-notify window nothing repeats.
	e.EvaluateOnce(ctx)
	assert.Len(t, notifier.messages, 1)

	// Strategy resumes: new heartbeat lands via registry -> flusher -> store.
	reg.RecordHeartbeat("python-client", "py-cc-01", "OptionsStrategyBasic")
	require.True(t, flusher.FlushOnce(ctx))

	e.EvaluateOnce(ctx)
	require.Len(t, notifier.messages, 2)
	assert.Contains(t, notifier.messages[1], "RECOVERED")
}
