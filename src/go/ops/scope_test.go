package ops

import (
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testRows() []StrategyRow {
	return []StrategyRow{
		{ClientID: "cc", Strategy: "CoveredCall", Symbols: []string{"AAPL", "NVDA"}, HeartbeatAge: 8 * time.Second, Open: 2, Filled: 5},
		{ClientID: "mr", Strategy: "MeanReversion", Symbols: []string{"COIN", "TSLA"}, HeartbeatAge: 11 * time.Second, Open: 1, Filled: 4},
		{ClientID: "mo", Strategy: "Momentum", Symbols: []string{"NVDA", "TSLA"}, HeartbeatAge: 95 * time.Second, Open: 0, Filled: 2},
	}
}

func ids(rows []StrategyRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ClientID)
	}
	return out
}

func TestScopeMatchesFilterSemantics(t *testing.T) {
	rows := testRows()
	cases := []struct {
		name  string
		scope Scope
		want  []string
	}{
		{"no filter matches all", Scope{SortKey: "name"}, []string{"cc", "mr", "mo"}},
		{"symbols union within dimension", Scope{Symbols: []string{"AAPL", "COIN"}, SortKey: "name"}, []string{"cc", "mr"}},
		{"symbol match is case-insensitive", Scope{Symbols: []string{"aapl"}, SortKey: "name"}, []string{"cc"}},
		{"strategies multi-select", Scope{Strategies: []string{"cc", "mo"}, SortKey: "name"}, []string{"cc", "mo"}},
		{"dimensions intersect", Scope{Symbols: []string{"AAPL", "COIN"}, Strategies: []string{"mr"}, SortKey: "name"}, []string{"mr"}},
		{"intersection can be empty", Scope{Symbols: []string{"AAPL"}, Strategies: []string{"mr"}, SortKey: "name"}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ids(tc.scope.FilterRows(rows))
			require.ElementsMatch(t, tc.want, got)
		})
	}
}

func TestFilterRowsSorts(t *testing.T) {
	rows := testRows()

	// hb (default): sick strategies float to top, descending heartbeat age.
	require.Equal(t, []string{"mo", "mr", "cc"}, ids(Scope{SortKey: "hb"}.FilterRows(rows)))
	// name: alphabetical by strategy name.
	require.Equal(t, []string{"cc", "mr", "mo"}, ids(Scope{SortKey: "name"}.FilterRows(rows)))
	// flow: filled+open descending.
	require.Equal(t, []string{"cc", "mr", "mo"}, ids(Scope{SortKey: "flow"}.FilterRows(rows)))
}

func TestParseScopeDefaultsAndRoundTrip(t *testing.T) {
	s := ParseScope(url.Values{})
	require.Equal(t, "1h", s.WindowKey)
	require.Equal(t, "hb", s.SortKey)
	require.False(t, s.Active())

	q := url.Values{"symbols": {"AAPL, COIN"}, "strategies": {"cc"}, "window": {"4h"}, "sort": {"flow"}}
	s = ParseScope(q)
	require.Equal(t, []string{"AAPL", "COIN"}, s.Symbols)
	require.Equal(t, []string{"cc"}, s.Strategies)
	require.True(t, s.Active())
	require.Equal(t, "AAPL,COIN", s.Query().Get("symbols"))
	require.Equal(t, "4h", s.Query().Get("window"))

	// Invalid values fall back to the handoff defaults.
	s = ParseScope(url.Values{"window": {"2d"}, "sort": {"bogus"}})
	require.Equal(t, "1h", s.WindowKey)
	require.Equal(t, "hb", s.SortKey)
}

func TestHealthOfBoundaries(t *testing.T) {
	cases := []struct {
		age  time.Duration
		want HealthState
	}{
		{59 * time.Second, HealthOK},
		{60 * time.Second, HealthStale},
		{299 * time.Second, HealthStale},
		{300 * time.Second, HealthStalled},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, HealthOf(tc.age), "age %s", tc.age)
	}
}
