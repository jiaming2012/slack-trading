package telemetry

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAlertStore struct {
	hbs    []HeartbeatStatus
	totals map[string]float64
	hbErr  error
}

func (f *fakeAlertStore) FleetHeartbeats(_ context.Context) ([]HeartbeatStatus, error) {
	return f.hbs, f.hbErr
}

func (f *fakeAlertStore) WindowedTotals(_ context.Context, _ string, _ time.Duration, _ string) (map[string]float64, error) {
	return f.totals, nil
}

type fakeNotifier struct {
	messages []string
	fail     bool
}

func (f *fakeNotifier) Notify(_ context.Context, msg string) error {
	if f.fail {
		return errors.New("slack down")
	}
	f.messages = append(f.messages, msg)
	return nil
}

func newTestEvaluator(store *fakeAlertStore, notifier *fakeNotifier) (*Evaluator, *time.Time) {
	e := NewEvaluator(store, notifier, AlertConfig{})
	clock := time.Date(2026, 7, 6, 9, 30, 0, 0, time.UTC)
	e.now = func() time.Time { return clock }
	return e, &clock
}

func staleStrategy(age time.Duration) HeartbeatStatus {
	return HeartbeatStatus{Source: "python-client", ClientID: "py-cc-01", Strategy: "OptionsStrategyBasic", Age: age}
}

func TestStalledStrategyAlertsWithIdentity(t *testing.T) {
	store := &fakeAlertStore{hbs: []HeartbeatStatus{staleStrategy(6 * time.Minute)}}
	notifier := &fakeNotifier{}
	e, _ := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())

	require.Len(t, notifier.messages, 1)
	assert.Contains(t, notifier.messages[0], "OptionsStrategyBasic")
	assert.Contains(t, notifier.messages[0], "py-cc-01")
	assert.Contains(t, notifier.messages[0], "STALE")
}

func TestHealthyFleetStaysSilent(t *testing.T) {
	store := &fakeAlertStore{hbs: []HeartbeatStatus{
		staleStrategy(10 * time.Second),
		{Source: "datasource:polygon", Age: 30 * time.Second},
		{Source: HeartbeatSourceServer, Age: 45 * time.Second},
	}}
	notifier := &fakeNotifier{}
	e, _ := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())
	assert.Empty(t, notifier.messages)
}

func TestDatasourceThresholdTighterThanStrategy(t *testing.T) {
	// 3m age: stale for a datasource (2m threshold), fine for a strategy (5m).
	store := &fakeAlertStore{hbs: []HeartbeatStatus{
		{Source: "datasource:polygon", Age: 3 * time.Minute},
		staleStrategy(3 * time.Minute),
	}}
	notifier := &fakeNotifier{}
	e, _ := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())
	require.Len(t, notifier.messages, 1)
	assert.Contains(t, notifier.messages[0], "polygon")
}

func TestServerHeartbeatNeverAlerts(t *testing.T) {
	store := &fakeAlertStore{hbs: []HeartbeatStatus{{Source: HeartbeatSourceServer, Age: 48 * time.Hour}}}
	notifier := &fakeNotifier{}
	e, _ := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())
	assert.Empty(t, notifier.messages, "server-death detection is an external watcher's job")
}

func TestPersistentBreachDedupAndRecovery(t *testing.T) {
	// Spec scenario: stalled for three hours → initial + hourly re-notifies
	// (≤4 messages), then exactly one recovery message.
	store := &fakeAlertStore{hbs: []HeartbeatStatus{staleStrategy(6 * time.Minute)}}
	notifier := &fakeNotifier{}
	e, clock := newTestEvaluator(store, notifier)

	start := *clock
	for elapsed := time.Duration(0); elapsed <= 3*time.Hour; elapsed += EvalInterval {
		*clock = start.Add(elapsed)
		e.EvaluateOnce(context.Background())
	}
	breachMsgs := len(notifier.messages)
	assert.GreaterOrEqual(t, breachMsgs, 2, "expect initial + hourly re-notifies")
	assert.LessOrEqual(t, breachMsgs, 4, "three hours must not exceed initial + 3 hourly re-notifies")

	// Heartbeats resume.
	store.hbs = []HeartbeatStatus{staleStrategy(5 * time.Second)}
	*clock = start.Add(3*time.Hour + EvalInterval)
	e.EvaluateOnce(context.Background())
	require.Len(t, notifier.messages, breachMsgs+1)
	assert.Contains(t, notifier.messages[breachMsgs], "RECOVERED")

	// And stays quiet once recovered.
	*clock = start.Add(3*time.Hour + 2*EvalInterval)
	e.EvaluateOnce(context.Background())
	assert.Len(t, notifier.messages, breachMsgs+1)
}

func TestErrorRateAlert(t *testing.T) {
	store := &fakeAlertStore{totals: map[string]float64{"error": 8, "panic": 5}}
	notifier := &fakeNotifier{}
	e, _ := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())
	require.Len(t, notifier.messages, 1)
	assert.Contains(t, notifier.messages[0], "Error rate")
	assert.Contains(t, notifier.messages[0], "13 errors")
}

func TestNotifyFailureRetriesNextTick(t *testing.T) {
	store := &fakeAlertStore{hbs: []HeartbeatStatus{staleStrategy(6 * time.Minute)}}
	notifier := &fakeNotifier{fail: true}
	e, clock := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())
	assert.Empty(t, notifier.messages)

	// Slack recovers; the very next tick delivers the still-active breach
	// without waiting for the re-notify interval.
	notifier.fail = false
	*clock = clock.Add(EvalInterval)
	e.EvaluateOnce(context.Background())
	require.Len(t, notifier.messages, 1)
	assert.True(t, strings.Contains(notifier.messages[0], "STALE"))
}

func TestHeartbeatQueryErrorDoesNotClearActiveAlerts(t *testing.T) {
	store := &fakeAlertStore{hbs: []HeartbeatStatus{staleStrategy(6 * time.Minute)}}
	notifier := &fakeNotifier{}
	e, clock := newTestEvaluator(store, notifier)

	e.EvaluateOnce(context.Background())
	require.Len(t, notifier.messages, 1)

	// A transient DB error yields an empty breach set for heartbeats; the
	// active alert must NOT be treated as recovered... it should send a
	// recovery only when a successful query shows health. Current design
	// reconciles against what it saw; a query error logs and yields no
	// heartbeat breaches, so guard: recovery fires only from a successful,
	// healthy read.
	store.hbErr = errors.New("db down")
	*clock = clock.Add(EvalInterval)
	e.EvaluateOnce(context.Background())
	for _, m := range notifier.messages[1:] {
		assert.NotContains(t, m, "RECOVERED", "a failed heartbeat query must not fake a recovery")
	}
}
