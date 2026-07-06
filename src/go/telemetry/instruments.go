package telemetry

import (
	"context"
)

// Counter is a monotonically increasing instrument. Nil until Bind() — call
// sites nil-check, matching the previous OTel instrument behavior.
type Counter struct {
	reg  *Registry
	name string
}

// Add records a counter increment. The context parameter is kept for
// call-site compatibility; recording is synchronous and never blocks.
func (c *Counter) Add(_ context.Context, delta int64, attrs ...Attrs) {
	if c == nil || c.reg == nil {
		return
	}
	c.reg.AddCounter(c.name, mergeAttrs(attrs), float64(delta))
}

// Gauge records the latest value of a measurement.
type Gauge struct {
	reg  *Registry
	name string
}

// Record sets the gauge's current value.
func (g *Gauge) Record(_ context.Context, value float64, attrs ...Attrs) {
	if g == nil || g.reg == nil {
		return
	}
	g.reg.SetGauge(g.name, mergeAttrs(attrs), value)
}

func mergeAttrs(list []Attrs) Attrs {
	switch len(list) {
	case 0:
		return Attrs{}
	case 1:
		return list[0]
	default:
		out := Attrs{}
		for _, a := range list {
			for k, v := range a {
				out[k] = v
			}
		}
		return out
	}
}

// Metric instruments — nil until Bind() is called (via Init).
var (
	OrdersPlaced      *Counter
	OrdersFilled      *Counter
	OrdersRejected    *Counter
	CandlesProcessed  *Counter
	SignalsGenerated  *Counter
	SignalsConsumed   *Counter
	ErrorsLogged      *Counter
	ActivePlaygrounds *Gauge
	OpenOrders        *Gauge
	UptimeSeconds     *Gauge
)

// Metric names. The "grodt." prefix is kept from the previous OTel naming so
// stored history reads the same across the migration.
const (
	MetricOrdersPlaced      = "grodt.orders.placed"
	MetricOrdersFilled      = "grodt.orders.filled"
	MetricOrdersRejected    = "grodt.orders.rejected"
	MetricCandlesProcessed  = "grodt.candles.processed"
	MetricSignalsGenerated  = "grodt.signals.generated"
	MetricSignalsConsumed   = "grodt.signals.consumed"
	MetricErrorsLogged      = "grodt.errors.logged"
	MetricActivePlaygrounds = "grodt.heartbeat.active_playgrounds"
	MetricOpenOrders        = "grodt.heartbeat.open_orders"
	MetricUptimeSeconds     = "grodt.heartbeat.uptime"
)

// Bind wires the package-level instruments to a registry.
func Bind(reg *Registry) {
	OrdersPlaced = &Counter{reg: reg, name: MetricOrdersPlaced}
	OrdersFilled = &Counter{reg: reg, name: MetricOrdersFilled}
	OrdersRejected = &Counter{reg: reg, name: MetricOrdersRejected}
	CandlesProcessed = &Counter{reg: reg, name: MetricCandlesProcessed}
	SignalsGenerated = &Counter{reg: reg, name: MetricSignalsGenerated}
	SignalsConsumed = &Counter{reg: reg, name: MetricSignalsConsumed}
	ErrorsLogged = &Counter{reg: reg, name: MetricErrorsLogged}
	ActivePlaygrounds = &Gauge{reg: reg, name: MetricActivePlaygrounds}
	OpenOrders = &Gauge{reg: reg, name: MetricOpenOrders}
	UptimeSeconds = &Gauge{reg: reg, name: MetricUptimeSeconds}
}

// ShouldEmitOrderTelemetry returns true if order telemetry should be emitted
// for the given playground environment. Only live and reconcile playgrounds
// produce telemetry; simulator playgrounds are excluded.
func ShouldEmitOrderTelemetry(env string) bool {
	return env == "live" || env == "reconcile"
}

// ClientIDOrEmpty safely dereferences a *string to a string for client_id.
// Returns empty string if the pointer is nil.
func ClientIDOrEmpty(clientID *string) string {
	if clientID != nil {
		return *clientID
	}
	return ""
}

// PlaygroundAttrs returns metric attributes for a playground, including
// environment, account_type, and client_id dimensions.
func PlaygroundAttrs(env string, accountType string, clientID string) Attrs {
	return Attrs{
		"environment":  env,
		"account_type": accountType,
		"client_id":    clientID,
	}
}
