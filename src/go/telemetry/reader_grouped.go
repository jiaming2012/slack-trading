package telemetry

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Grouped read functions added for the live-ops dashboard's postgres reader.
// Same contract as reader.go: external consumers call these; nobody outside
// the module touches telemetry.* tables.

// labelKeyPattern guards the dynamically-built jsonb accessors. Keys come
// from code, not users, but defense-in-depth costs one regexp.
var labelKeyPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// LabeledTotal is a windowed counter total for one combination of the
// requested label keys.
type LabeledTotal struct {
	Labels map[string]string
	Value  float64
}

// WindowedTotalsByLabels sums a counter over the trailing window grouped by
// several label keys at once.
func (s *Store) WindowedTotalsByLabels(ctx context.Context, name string, window time.Duration, keys []string) ([]LabeledTotal, error) {
	if len(keys) == 0 {
		return nil, fmt.Errorf("telemetry: WindowedTotalsByLabels needs at least one key")
	}
	sel := make([]string, len(keys))
	group := make([]string, len(keys))
	for i, k := range keys {
		if !labelKeyPattern.MatchString(k) {
			return nil, fmt.Errorf("telemetry: invalid label key %q", k)
		}
		sel[i] = fmt.Sprintf("COALESCE(labels->>'%s', '')", k)
		group[i] = fmt.Sprintf("%d", i+1)
	}

	q := fmt.Sprintf(
		`SELECT %s, SUM(value)
         FROM telemetry.metric_points
         WHERE name = $1 AND kind = 'counter' AND recorded_at >= $2
         GROUP BY %s`,
		strings.Join(sel, ", "), strings.Join(group, ", "))

	rows, err := s.pool.Query(ctx, q, name, time.Now().Add(-window))
	if err != nil {
		return nil, fmt.Errorf("telemetry: grouped totals for %s: %w", name, err)
	}
	defer rows.Close()

	var out []LabeledTotal
	for rows.Next() {
		vals := make([]string, len(keys))
		dest := make([]any, 0, len(keys)+1)
		for i := range vals {
			dest = append(dest, &vals[i])
		}
		var sum float64
		dest = append(dest, &sum)
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("telemetry: scan grouped totals: %w", err)
		}
		labels := make(map[string]string, len(keys))
		for i, k := range keys {
			labels[k] = vals[i]
		}
		out = append(out, LabeledTotal{Labels: labels, Value: sum})
	}
	return out, rows.Err()
}

// SeriesBucketsWhere is SeriesBuckets restricted to points whose labelKey is
// one of values (empty values means no restriction).
func (s *Store) SeriesBucketsWhere(ctx context.Context, name string, window, bucket time.Duration, labelKey string, values []string) ([]Bucket, error) {
	if len(values) == 0 {
		return s.SeriesBuckets(ctx, name, window, bucket)
	}
	if !labelKeyPattern.MatchString(labelKey) {
		return nil, fmt.Errorf("telemetry: invalid label key %q", labelKey)
	}

	q := fmt.Sprintf(
		`SELECT to_timestamp(floor(extract(epoch FROM recorded_at) / $3) * $3) AS bucket_start, SUM(value)
         FROM telemetry.metric_points
         WHERE name = $1 AND kind = 'counter' AND recorded_at >= $2
           AND labels->>'%s' = ANY($4)
         GROUP BY 1
         ORDER BY 1`, labelKey)

	rows, err := s.pool.Query(ctx, q, name, time.Now().Add(-window), bucket.Seconds(), values)
	if err != nil {
		return nil, fmt.Errorf("telemetry: filtered series buckets for %s: %w", name, err)
	}
	defer rows.Close()

	var out []Bucket
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Start, &b.Value); err != nil {
			return nil, fmt.Errorf("telemetry: scan filtered bucket: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
