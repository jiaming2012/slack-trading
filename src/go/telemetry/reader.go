package telemetry

import (
	"context"
	"fmt"
	"time"
)

// Read-side query surface. External consumers (the live-ops dashboard's
// reader, status tooling, the alert evaluator) use these functions; direct
// SQL against telemetry.* from other packages is out of contract.

// HeartbeatStatus is a heartbeats row plus its age at query time.
type HeartbeatStatus struct {
	Source   string
	ClientID string
	Strategy string
	LastSeen time.Time
	Age      time.Duration
}

// FleetHeartbeats returns every heartbeat row with its current age.
func (s *Store) FleetHeartbeats(ctx context.Context) ([]HeartbeatStatus, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT source, client_id, strategy, last_seen, now() - last_seen
         FROM telemetry.heartbeats
         ORDER BY source, client_id, strategy`)
	if err != nil {
		return nil, fmt.Errorf("telemetry: fleet heartbeats: %w", err)
	}
	defer rows.Close()

	var out []HeartbeatStatus
	for rows.Next() {
		var hb HeartbeatStatus
		if err := rows.Scan(&hb.Source, &hb.ClientID, &hb.Strategy, &hb.LastSeen, &hb.Age); err != nil {
			return nil, fmt.Errorf("telemetry: scan heartbeat: %w", err)
		}
		out = append(out, hb)
	}
	return out, rows.Err()
}

// WindowedTotals sums a counter over the trailing window, grouped by one
// label (pass "" to get a single total under the empty key).
func (s *Store) WindowedTotals(ctx context.Context, name string, window time.Duration, groupLabel string) (map[string]float64, error) {
	since := time.Now().Add(-window)
	rows, err := s.pool.Query(ctx,
		`SELECT COALESCE(labels->>$3, ''), SUM(value)
         FROM telemetry.metric_points
         WHERE name = $1 AND kind = 'counter' AND recorded_at >= $2
         GROUP BY 1`,
		name, since, groupLabel)
	if err != nil {
		return nil, fmt.Errorf("telemetry: windowed totals for %s: %w", name, err)
	}
	defer rows.Close()

	out := map[string]float64{}
	for rows.Next() {
		var key string
		var sum float64
		if err := rows.Scan(&key, &sum); err != nil {
			return nil, fmt.Errorf("telemetry: scan totals: %w", err)
		}
		out[key] = sum
	}
	return out, rows.Err()
}

// Bucket is one time bucket of a counter series.
type Bucket struct {
	Start time.Time
	Value float64
}

// SeriesBuckets returns a counter summed into fixed-width time buckets over
// the trailing window, oldest first. Empty buckets are omitted.
func (s *Store) SeriesBuckets(ctx context.Context, name string, window, bucket time.Duration) ([]Bucket, error) {
	since := time.Now().Add(-window)
	rows, err := s.pool.Query(ctx,
		`SELECT to_timestamp(floor(extract(epoch FROM recorded_at) / $3) * $3) AS bucket_start, SUM(value)
         FROM telemetry.metric_points
         WHERE name = $1 AND kind = 'counter' AND recorded_at >= $2
         GROUP BY 1
         ORDER BY 1`,
		name, since, bucket.Seconds())
	if err != nil {
		return nil, fmt.Errorf("telemetry: series buckets for %s: %w", name, err)
	}
	defer rows.Close()

	var out []Bucket
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Start, &b.Value); err != nil {
			return nil, fmt.Errorf("telemetry: scan bucket: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GaugeValue is the most recent recording of a gauge series.
type GaugeValue struct {
	Attrs      map[string]string
	Value      float64
	RecordedAt time.Time
}

// LatestGauges returns the newest value per label set for a gauge.
func (s *Store) LatestGauges(ctx context.Context, name string) ([]GaugeValue, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT DISTINCT ON (labels) labels, value, recorded_at
         FROM telemetry.metric_points
         WHERE name = $1 AND kind = 'gauge'
         ORDER BY labels, recorded_at DESC`,
		name)
	if err != nil {
		return nil, fmt.Errorf("telemetry: latest gauges for %s: %w", name, err)
	}
	defer rows.Close()

	var out []GaugeValue
	for rows.Next() {
		var gv GaugeValue
		if err := rows.Scan(&gv.Attrs, &gv.Value, &gv.RecordedAt); err != nil {
			return nil, fmt.Errorf("telemetry: scan gauge: %w", err)
		}
		out = append(out, gv)
	}
	return out, rows.Err()
}
