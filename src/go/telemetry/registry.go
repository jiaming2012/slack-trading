package telemetry

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// Attrs are metric label key/value pairs. Label sets are closed (symbol,
// environment, client_id, signal_type, ...) — the registry guards against
// unbounded cardinality with maxSeries.
type Attrs map[string]string

// Point is one flushed metric sample. Counters flush as deltas since the
// previous flush; gauges flush as the latest recorded value.
type Point struct {
	Name       string
	Kind       string // "counter" | "gauge"
	Attrs      Attrs
	Value      float64
	RecordedAt time.Time
}

// HeartbeatRow is a last-seen record for a heartbeat source.
type HeartbeatRow struct {
	Source   string
	ClientID string
	Strategy string
	LastSeen time.Time
}

const (
	KindCounter = "counter"
	KindGauge   = "gauge"

	// DefaultMaxSeries bounds registry memory. Exceeding it drops new series
	// and increments the guard metric so the bug is visible in the store.
	DefaultMaxSeries = 4096

	// MetricDroppedSeries is the max-series guard metric.
	MetricDroppedSeries = "telemetry.registry.dropped_series"
)

type seriesEntry struct {
	name  string
	attrs Attrs
	value float64
}

// Registry accumulates metric values in memory. Recording is synchronous,
// never performs I/O, and never returns an error to the caller.
type Registry struct {
	mu         sync.Mutex
	counters   map[string]*seriesEntry
	gauges     map[string]*seriesEntry
	heartbeats map[string]HeartbeatRow
	maxSeries  int
	dropped    int64
	now        func() time.Time
	hook       func(name string) // write hook (Pulse); called outside the lock
}

// SetWriteHook registers a callback invoked after every write with the
// metric name (heartbeats use the pseudo-name "heartbeat"). Set once at
// wiring time, before concurrent recording starts.
func (r *Registry) SetWriteHook(hook func(name string)) {
	r.hook = hook
}

func (r *Registry) fireHook(name string) {
	if r.hook != nil {
		r.hook(name)
	}
}

func NewRegistry() *Registry {
	return &Registry{
		counters:   make(map[string]*seriesEntry),
		gauges:     make(map[string]*seriesEntry),
		heartbeats: make(map[string]HeartbeatRow),
		maxSeries:  DefaultMaxSeries,
		now:        time.Now,
	}
}

func seriesKey(name string, attrs Attrs) string {
	if len(attrs) == 0 {
		return name
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(name)
	for _, k := range keys {
		b.WriteByte('|')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(attrs[k])
	}
	return b.String()
}

func copyAttrs(attrs Attrs) Attrs {
	if len(attrs) == 0 {
		return Attrs{}
	}
	out := make(Attrs, len(attrs))
	for k, v := range attrs {
		out[k] = v
	}
	return out
}

// AddCounter accumulates a counter delta.
func (r *Registry) AddCounter(name string, attrs Attrs, delta float64) {
	r.mu.Lock()
	r.upsertLocked(r.counters, name, attrs, delta, true)
	r.mu.Unlock()
	r.fireHook(name)
}

// SetGauge records the latest value of a gauge.
func (r *Registry) SetGauge(name string, attrs Attrs, value float64) {
	r.mu.Lock()
	r.upsertLocked(r.gauges, name, attrs, value, false)
	r.mu.Unlock()
	r.fireHook(name)
}

// RecordHeartbeat updates the last-seen time for a heartbeat source.
func (r *Registry) RecordHeartbeat(source, clientID, strategy string) {
	r.RecordHeartbeatAt(source, clientID, strategy, time.Time{})
}

// RecordHeartbeatAt records a heartbeat with an explicit timestamp (zero
// means "now"). Later timestamps win.
func (r *Registry) RecordHeartbeatAt(source, clientID, strategy string, at time.Time) {
	r.mu.Lock()
	if at.IsZero() {
		at = r.now()
	}
	key := source + "|" + clientID + "|" + strategy
	if existing, ok := r.heartbeats[key]; ok && existing.LastSeen.After(at) {
		r.mu.Unlock()
		return
	}
	r.heartbeats[key] = HeartbeatRow{Source: source, ClientID: clientID, Strategy: strategy, LastSeen: at}
	r.mu.Unlock()
	r.fireHook("heartbeat")
}

func (r *Registry) upsertLocked(m map[string]*seriesEntry, name string, attrs Attrs, v float64, accumulate bool) {
	key := seriesKey(name, attrs)
	entry, ok := m[key]
	if !ok {
		if len(r.counters)+len(r.gauges) >= r.maxSeries {
			r.dropped++
			return
		}
		entry = &seriesEntry{name: name, attrs: copyAttrs(attrs)}
		m[key] = entry
	}
	if accumulate {
		entry.value += v
	} else {
		entry.value = v
	}
}

// Snapshot drains counter deltas and heartbeats, and reads current gauge
// values, stamping every point with now. Counters reset to zero; gauges keep
// their latest value for the next snapshot.
func (r *Registry) Snapshot(now time.Time) ([]Point, []HeartbeatRow) {
	r.mu.Lock()
	defer r.mu.Unlock()

	points := make([]Point, 0, len(r.counters)+len(r.gauges)+1)
	for key, e := range r.counters {
		if e.value == 0 {
			continue
		}
		points = append(points, Point{Name: e.name, Kind: KindCounter, Attrs: copyAttrs(e.attrs), Value: e.value, RecordedAt: now})
		delete(r.counters, key)
	}
	for _, e := range r.gauges {
		points = append(points, Point{Name: e.name, Kind: KindGauge, Attrs: copyAttrs(e.attrs), Value: e.value, RecordedAt: now})
	}
	if r.dropped > 0 {
		points = append(points, Point{Name: MetricDroppedSeries, Kind: KindCounter, Attrs: Attrs{}, Value: float64(r.dropped), RecordedAt: now})
		r.dropped = 0
	}

	hbs := make([]HeartbeatRow, 0, len(r.heartbeats))
	for key, hb := range r.heartbeats {
		hbs = append(hbs, hb)
		delete(r.heartbeats, key)
	}
	return points, hbs
}

// Restore re-accumulates counter points and re-merges heartbeats after a
// failed flush so the data is retried on the next tick. Gauge points are
// dropped — the registry already holds their latest values.
func (r *Registry) Restore(points []Point, hbs []HeartbeatRow) {
	r.mu.Lock()
	for _, p := range points {
		if p.Kind == KindCounter {
			r.upsertLocked(r.counters, p.Name, p.Attrs, p.Value, true)
		}
	}
	r.mu.Unlock()
	for _, hb := range hbs {
		r.RecordHeartbeatAt(hb.Source, hb.ClientID, hb.Strategy, hb.LastSeen)
	}
}
