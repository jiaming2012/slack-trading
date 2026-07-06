package ops

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWorstHealthRollup(t *testing.T) {
	row := func(age time.Duration) StrategyRow { return StrategyRow{HeartbeatAge: age} }
	cases := []struct {
		name string
		rows []StrategyRow
		want HealthState
	}{
		{"all healthy", []StrategyRow{row(5 * time.Second), row(30 * time.Second)}, HealthOK},
		{"one stale", []StrategyRow{row(5 * time.Second), row(90 * time.Second)}, HealthStale},
		{"one stalled beats stale", []StrategyRow{row(90 * time.Second), row(600 * time.Second)}, HealthStalled},
		{"empty fleet is ok", nil, HealthOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, worstHealth(tc.rows))
		})
	}
}

func TestKPIWorstStateColoring(t *testing.T) {
	row := func(age time.Duration) StrategyRow { return StrategyRow{HeartbeatAge: age} }
	cases := []struct {
		name      string
		rows      []StrategyRow
		wantClass string
		wantValue string
	}{
		{"green when all healthy", []StrategyRow{row(time.Second), row(2 * time.Second)}, "text-success", "2/2"},
		{"amber when any stale", []StrategyRow{row(time.Second), row(95 * time.Second)}, "text-warning", "1/2"},
		{"red when any stalled", []StrategyRow{row(time.Second), row(95 * time.Second), row(301 * time.Second)}, "text-error", "1/3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kpis := buildKPIs(tc.rows, nil, Scope{WindowKey: "1h"})
			health := kpis.Cards[0]
			require.Equal(t, tc.wantClass, health.Class)
			require.Equal(t, tc.wantValue, health.Value)
		})
	}
}

func TestKPIWindowedLabels(t *testing.T) {
	kpis := buildKPIs(nil, nil, Scope{WindowKey: "15m"})
	require.Equal(t, "Orders filled · today", kpis.Cards[1].Label)
	require.Equal(t, "Orders rejected · 15m", kpis.Cards[2].Label)
	require.Equal(t, "Signals generated · 15m", kpis.Cards[3].Label)
}

// TestFixtureWindowScaling pins the fixture's per-window multipliers through
// the reader seam (SignalCounts is the window-scoped method).
func TestFixtureWindowScaling(t *testing.T) {
	reader := NewFixtureReader()
	// py-cc-01's covered_call base (1h) count is 5.
	scopeFor := func(window string) Scope {
		return Scope{Strategies: []string{"py-cc-01"}, WindowKey: window, SortKey: "hb"}
	}
	cases := []struct {
		window string
		want   int
	}{
		{"15m", 1}, // 5 * 0.25 floors to 1
		{"1h", 5},
		{"4h", 15},
		{"today", 32}, // 5 * 6.5 truncates to 32
	}
	for _, tc := range cases {
		t.Run(tc.window, func(t *testing.T) {
			counts, err := reader.SignalCounts(context.Background(), scopeFor(tc.window))
			require.NoError(t, err)
			require.Len(t, counts, 1)
			require.Equal(t, "covered_call", counts[0].Type)
			require.Equal(t, tc.want, counts[0].Count)
		})
	}
}

func TestSparkPoints(t *testing.T) {
	// Normalized into the 120x28 viewBox with 2px vertical padding.
	require.Equal(t, "0.0,26.0 60.0,14.0 120.0,2.0", sparkPoints([]float64{0, 1, 2}))
	// Flat series renders as a midline, not a divide-by-zero.
	require.Equal(t, "0.0,14.0 120.0,14.0", sparkPoints([]float64{3, 3}))
	require.Equal(t, "", sparkPoints(nil))
}

func TestFormatHelpers(t *testing.T) {
	require.Equal(t, "8s ago", formatAge(8*time.Second))
	require.Equal(t, "95s ago", formatAge(95*time.Second))
	require.Equal(t, "6m ago", formatAge(390*time.Second))
	require.Equal(t, "3d 14h 22m", formatUptime(3*24*time.Hour+14*time.Hour+22*time.Minute))
	require.Equal(t, "18,240", formatThousands(18240))
	require.Equal(t, "912", formatThousands(912))
}
