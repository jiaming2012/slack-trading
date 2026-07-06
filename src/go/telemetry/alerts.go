package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// Alerting evaluates rules against the STORE (not the in-memory registry) on
// a fixed cadence. That is deliberate: an alert firing also proves the
// persistence path works. If the flush path breaks while strategies keep
// running, heartbeat rows go stale and staleness alerts fire — a pipeline
// failure is visible, never silent.

// EvalInterval is the alert evaluation cadence.
const EvalInterval = 30 * time.Second

// AlertConfig holds rule thresholds. Zero values take defaults.
type AlertConfig struct {
	StrategyStaleAfter   time.Duration // strategy heartbeat age → alert
	DatasourceStaleAfter time.Duration // datasource heartbeat age → alert
	ErrorRateWindow      time.Duration // trailing window for the error count
	ErrorRateThreshold   float64       // errors within window → alert
	RenotifyEvery        time.Duration // re-notify cadence while breached
}

func (c AlertConfig) withDefaults() AlertConfig {
	if c.StrategyStaleAfter == 0 {
		c.StrategyStaleAfter = 5 * time.Minute
	}
	if c.DatasourceStaleAfter == 0 {
		c.DatasourceStaleAfter = 2 * time.Minute
	}
	if c.ErrorRateWindow == 0 {
		c.ErrorRateWindow = 5 * time.Minute
	}
	if c.ErrorRateThreshold == 0 {
		c.ErrorRateThreshold = 10
	}
	if c.RenotifyEvery == 0 {
		c.RenotifyEvery = time.Hour
	}
	return c
}

// Notifier delivers alert messages. Implemented by SlackWebhookNotifier in
// production and a fake in tests.
type Notifier interface {
	Notify(ctx context.Context, message string) error
}

// SlackWebhookNotifier posts messages to a Slack incoming webhook.
type SlackWebhookNotifier struct {
	WebhookURL string
	Client     *http.Client
}

func NewSlackWebhookNotifier(webhookURL string) *SlackWebhookNotifier {
	return &SlackWebhookNotifier{WebhookURL: webhookURL, Client: &http.Client{Timeout: 10 * time.Second}}
}

func (s *SlackWebhookNotifier) Notify(ctx context.Context, message string) error {
	payload, err := json.Marshal(map[string]string{"text": message})
	if err != nil {
		return fmt.Errorf("telemetry alerts: marshal slack payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("telemetry alerts: build slack request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.Client.Do(req)
	if err != nil {
		return fmt.Errorf("telemetry alerts: post to slack: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("telemetry alerts: slack returned %d", resp.StatusCode)
	}
	return nil
}

// alertStore is the read surface the evaluator needs; *Store satisfies it.
type alertStore interface {
	FleetHeartbeats(ctx context.Context) ([]HeartbeatStatus, error)
	WindowedTotals(ctx context.Context, name string, window time.Duration, groupLabel string) (map[string]float64, error)
}

// alertState tracks de-dup per alert key: fire once on breach, re-notify at
// most every RenotifyEvery while breached, recovery notice on clear.
type alertState struct {
	lastNotified time.Time
}

// Evaluator runs the alert rules.
type Evaluator struct {
	store    alertStore
	notifier Notifier
	cfg      AlertConfig
	active   map[string]*alertState
	now      func() time.Time
}

func NewEvaluator(store alertStore, notifier Notifier, cfg AlertConfig) *Evaluator {
	return &Evaluator{
		store:    store,
		notifier: notifier,
		cfg:      cfg.withDefaults(),
		active:   map[string]*alertState{},
		now:      time.Now,
	}
}

// Run evaluates on every tick until ctx is cancelled.
func (e *Evaluator) Run(ctx context.Context) {
	ticker := time.NewTicker(EvalInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info("telemetry: alert evaluator stopping")
			return
		case <-ticker.C:
			e.EvaluateOnce(ctx)
		}
	}
}

// EvaluateOnce runs all rules against the store and reconciles alert states.
// A rule domain whose query FAILS is excluded from reconciliation entirely —
// a broken read must never masquerade as a recovery.
func (e *Evaluator) EvaluateOnce(ctx context.Context) {
	breached := map[string]string{} // key -> message
	staleEvaluated := false
	errorsEvaluated := false

	hbs, err := e.store.FleetHeartbeats(ctx)
	if err != nil {
		log.Errorf("telemetry alerts: heartbeat query failed: %v", err)
	} else {
		staleEvaluated = true
		for _, hb := range hbs {
			key, msg := e.checkHeartbeat(hb)
			if key != "" {
				breached[key] = msg
			}
		}
	}

	totals, err := e.store.WindowedTotals(ctx, MetricErrorsLogged, e.cfg.ErrorRateWindow, "")
	if err != nil {
		log.Errorf("telemetry alerts: error-rate query failed: %v", err)
	} else {
		errorsEvaluated = true
		var count float64
		for _, v := range totals {
			count += v
		}
		if count > e.cfg.ErrorRateThreshold {
			breached["error-rate"] = fmt.Sprintf(":rotating_light: *Error rate*: %.0f errors logged in the last %s (threshold %.0f)", count, e.cfg.ErrorRateWindow, e.cfg.ErrorRateThreshold)
		}
	}

	evaluated := func(key string) bool {
		if strings.HasPrefix(key, "stale|") {
			return staleEvaluated
		}
		return errorsEvaluated
	}
	e.reconcile(ctx, breached, evaluated)
}

// checkHeartbeat returns (alertKey, message) when hb breaches its rule, or
// ("", "") when healthy or exempt.
func (e *Evaluator) checkHeartbeat(hb HeartbeatStatus) (string, string) {
	var threshold time.Duration
	var what string
	switch {
	case hb.Source == HeartbeatSourceServer:
		// The evaluator runs inside the server; it cannot outlive it.
		// Server-death detection is an explicit non-goal (external watcher).
		return "", ""
	case strings.HasPrefix(hb.Source, "datasource:"):
		threshold = e.cfg.DatasourceStaleAfter
		what = fmt.Sprintf("Datasource *%s*", strings.TrimPrefix(hb.Source, "datasource:"))
	default:
		threshold = e.cfg.StrategyStaleAfter
		what = fmt.Sprintf("Strategy *%s* (client `%s`)", hb.Strategy, hb.ClientID)
	}
	if hb.Age < threshold {
		return "", ""
	}
	key := "stale|" + hb.Source + "|" + hb.ClientID + "|" + hb.Strategy
	msg := fmt.Sprintf(":warning: %s heartbeat is STALE — last seen %s ago (threshold %s)", what, hb.Age.Round(time.Second), threshold)
	return key, msg
}

// reconcile fires new breaches, re-notifies persistent ones, and sends
// recovery notices for cleared ones. Recovery is only trusted for keys whose
// rule domain was successfully evaluated this round.
func (e *Evaluator) reconcile(ctx context.Context, breached map[string]string, evaluated func(key string) bool) {
	now := e.now()

	for key, msg := range breached {
		state, wasActive := e.active[key]
		if !wasActive {
			e.active[key] = &alertState{}
			if e.notify(ctx, msg) {
				e.active[key].lastNotified = now
			}
			continue
		}
		if now.Sub(state.lastNotified) >= e.cfg.RenotifyEvery {
			if e.notify(ctx, msg+" _(still breached)_") {
				state.lastNotified = now
			}
		}
	}

	for key := range e.active {
		if _, still := breached[key]; still {
			continue
		}
		if !evaluated(key) {
			continue // query failed this round — absence proves nothing
		}
		if e.notify(ctx, fmt.Sprintf(":white_check_mark: RECOVERED: `%s` is healthy again", key)) {
			delete(e.active, key)
		}
	}
}

// notify sends and reports success; failures are logged and the state is not
// advanced, so delivery retries on the next evaluation.
func (e *Evaluator) notify(ctx context.Context, msg string) bool {
	if err := e.notifier.Notify(ctx, msg); err != nil {
		log.Errorf("telemetry alerts: notify failed (will retry next tick): %v", err)
		return false
	}
	return true
}
