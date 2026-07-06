package ops

import (
	"context"
	"time"
)

// TelemetryReader is the dashboard's single data seam, shaped by the panels
// rather than by storage. Two adapters exist: fixtureReader (deterministic,
// for dev and handler tests) and postgresReader (the telemetry store).
// Nothing in this package may query telemetry.* tables directly.
type TelemetryReader interface {
	// Fleet returns the unfiltered fleet with window-scoped Signals/Rejects
	// columns; filtering and sorting stay server-side in scope.FilterRows.
	Fleet(ctx context.Context, scope Scope) (FleetSnapshot, error)
	OrderSeries(ctx context.Context, scope Scope) (OrderSeries, error)
	SignalCounts(ctx context.Context, scope Scope) ([]SignalCount, error)
	CandleStats(ctx context.Context, scope Scope) ([]CandleStat, error)
	RecentOrderEvents(ctx context.Context, scope Scope, limit int) ([]OrderEvent, error)
	Infra(ctx context.Context) (InfraStatus, error)
}

// StrategyRow is one fleet-table row.
type StrategyRow struct {
	ClientID      string
	Strategy      string
	Type          string // signal_type family, e.g. covered_call
	Symbols       []string
	HeartbeatAge  time.Duration
	CandlesPerMin float64
	Open          int
	Filled        int // today
	Signals       int // within scope window
	Rejects       int // within scope window
}

// FleetSnapshot is the unfiltered fleet; scoping and sorting are applied
// server-side by the handlers (scope.go), so both readers stay dumb.
type FleetSnapshot struct {
	Rows []StrategyRow
}

// OrderSeries is the placed-vs-filled chart: cumulative counts for today,
// bucketed, aligned by index.
type OrderSeries struct {
	Times  []time.Time
	Placed []int
	Filled []int
}

// SignalCount is one row of the signals-by-type breakdown for the scope
// window.
type SignalCount struct {
	Type  string
	Count int
}

// CandleStat is one candles-processed table row.
type CandleStat struct {
	Symbol string
	Period string
	PerMin float64
	Total  int
	Spark  []float64 // recent per-bucket counts for the sparkline
}

// OrderEvent is one recent-order-events row.
type OrderEvent struct {
	Time       time.Time
	Event      string // order_placed | order_filled | order_rejected
	Instrument string
	Side       string
	Qty        float64
	Price      float64
	ClientID   string
}

// InfraStatus is the infra strip: shared infrastructure, deliberately
// separate from per-strategy data.
type InfraStatus struct {
	ServerUptime   time.Duration
	DatasourceName string
	DatasourceAge  time.Duration
	IngestPerMin   float64
}

// HealthState classifies a heartbeat age per the handoff thresholds.
type HealthState string

const (
	HealthOK      HealthState = "ok"    // < 60s
	HealthStale   HealthState = "warn"  // 60s–300s
	HealthStalled HealthState = "down"  // >= 300s
)

// HealthOf applies the spec thresholds: below 60s ok, 60s to below 300s
// stale, 300s and above stalled.
func HealthOf(age time.Duration) HealthState {
	switch {
	case age < 60*time.Second:
		return HealthOK
	case age < 300*time.Second:
		return HealthStale
	default:
		return HealthStalled
	}
}
