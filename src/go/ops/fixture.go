package ops

import (
	"context"
	"time"
)

// fixtureReader is the deterministic TelemetryReader adapter: dev mode and
// handler tests run against it, mirroring the design prototype's mock data
// (including per-window scaling). No I/O anywhere.
type fixtureReader struct{}

// NewFixtureReader returns the deterministic fixture adapter.
func NewFixtureReader() TelemetryReader {
	return fixtureReader{}
}

// windowScale mirrors the prototype: per-window multipliers applied to the
// 1h base figures.
func windowScale(windowKey string) float64 {
	switch windowKey {
	case "15m":
		return 0.25
	case "4h":
		return 3
	case "today":
		return 6.5
	default: // 1h
		return 1
	}
}

func scaleInt(base int, windowKey string) int {
	v := int(float64(base) * windowScale(windowKey))
	if base > 0 && v == 0 {
		v = 1
	}
	return v
}

var fixtureFleet = []StrategyRow{
	{ClientID: "py-cc-01", Strategy: "OptionsStrategyBasic", Type: "covered_call", Symbols: []string{"AAPL", "NVDA"}, HeartbeatAge: 8 * time.Second, CandlesPerMin: 2.0, Open: 2, Filled: 5, Signals: 5, Rejects: 0},
	{ClientID: "py-mr-01", Strategy: "MeanReversionStrategy", Type: "mean_reversion", Symbols: []string{"COIN", "TSLA"}, HeartbeatAge: 11 * time.Second, CandlesPerMin: 2.0, Open: 1, Filled: 4, Signals: 2, Rejects: 0},
	{ClientID: "py-mo-01", Strategy: "MomentumV2", Type: "momentum", Symbols: []string{"NVDA", "TSLA"}, HeartbeatAge: 95 * time.Second, CandlesPerMin: 1.0, Open: 0, Filled: 2, Signals: 3, Rejects: 1},
	{ClientID: "py-pt-01", Strategy: "PairsTrade", Type: "pairs_trade", Symbols: []string{"AAPL", "COIN"}, HeartbeatAge: 6 * time.Second, CandlesPerMin: 2.0, Open: 1, Filled: 3, Signals: 1, Rejects: 0},
}

// fixtureDay anchors all fixture timestamps (a Monday, market open 09:30).
var fixtureDay = time.Date(2026, 7, 6, 9, 30, 0, 0, time.UTC)

func (fixtureReader) Fleet(_ context.Context, scope Scope) (FleetSnapshot, error) {
	rows := make([]StrategyRow, len(fixtureFleet))
	copy(rows, fixtureFleet)
	for i := range rows {
		rows[i].Signals = scaleInt(rows[i].Signals, scope.WindowKey)
		if rows[i].Rejects > 0 {
			rows[i].Rejects = scaleInt(rows[i].Rejects, scope.WindowKey)
		}
	}
	return FleetSnapshot{Rows: rows}, nil
}

func (fixtureReader) OrderSeries(_ context.Context, scope Scope) (OrderSeries, error) {
	placedSteps := []int{0, 1, 1, 2, 3, 3, 4, 6, 6, 7, 8, 8, 9, 11, 11, 12, 12, 13}
	filledSteps := []int{0, 0, 1, 2, 2, 3, 4, 5, 6, 6, 7, 8, 8, 10, 11, 11, 12, 12}

	// Scoping shrinks the series deterministically: each filtered-out
	// strategy removes a fixed share.
	share := fixtureScopeShare(scope)
	s := OrderSeries{}
	for i := range placedSteps {
		s.Times = append(s.Times, fixtureDay.Add(time.Duration(i)*15*time.Minute))
		s.Placed = append(s.Placed, int(float64(placedSteps[i])*share))
		s.Filled = append(s.Filled, int(float64(filledSteps[i])*share))
	}
	return s, nil
}

func (fixtureReader) SignalCounts(_ context.Context, scope Scope) ([]SignalCount, error) {
	var out []SignalCount
	for _, row := range fixtureFleet {
		if !scope.Matches(row) {
			continue
		}
		out = append(out, SignalCount{Type: row.Type, Count: scaleInt(row.Signals, scope.WindowKey)})
	}
	return out, nil
}

var fixtureCandles = []CandleStat{
	{Symbol: "AAPL", Period: "1m", PerMin: 1.0, Total: 18240, Spark: []float64{4, 5, 5, 6, 5, 7, 6, 8, 7, 9, 8, 9}},
	{Symbol: "AAPL", Period: "5m", PerMin: 0.2, Total: 3648, Spark: []float64{2, 2, 3, 2, 3, 3, 4, 3, 4, 4, 5, 4}},
	{Symbol: "COIN", Period: "1m", PerMin: 1.0, Total: 36412, Spark: []float64{5, 6, 5, 7, 8, 7, 9, 8, 10, 9, 11, 10}},
	{Symbol: "NVDA", Period: "1m", PerMin: 1.0, Total: 18238, Spark: []float64{6, 5, 7, 6, 8, 9, 8, 10, 9, 8, 10, 11}},
	{Symbol: "TSLA", Period: "1m", PerMin: 1.0, Total: 36405, Spark: []float64{5, 5, 6, 7, 6, 8, 7, 9, 10, 9, 11, 12}},
}

func (fixtureReader) CandleStats(_ context.Context, scope Scope) ([]CandleStat, error) {
	symbolsInScope := fixtureSymbolsInScope(scope)
	var out []CandleStat
	for _, c := range fixtureCandles {
		if _, ok := symbolsInScope[c.Symbol]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

var fixtureEvents = []OrderEvent{
	{Time: fixtureDay.Add(251 * time.Minute), Event: "order_filled", Instrument: "AAPL 07/18 232.5C", Side: "sell_to_open", Qty: 2, Price: 3.15, ClientID: "py-cc-01"},
	{Time: fixtureDay.Add(248 * time.Minute), Event: "order_placed", Instrument: "AAPL 07/18 232.5C", Side: "sell_to_open", Qty: 2, Price: 3.20, ClientID: "py-cc-01"},
	{Time: fixtureDay.Add(232 * time.Minute), Event: "order_filled", Instrument: "COIN", Side: "buy", Qty: 40, Price: 268.40, ClientID: "py-mr-01"},
	{Time: fixtureDay.Add(231 * time.Minute), Event: "order_placed", Instrument: "COIN", Side: "buy", Qty: 40, Price: 268.55, ClientID: "py-mr-01"},
	{Time: fixtureDay.Add(208 * time.Minute), Event: "order_rejected", Instrument: "NVDA 07/18 165C", Side: "sell_to_open", Qty: 1, Price: 4.80, ClientID: "py-mo-01"},
	{Time: fixtureDay.Add(181 * time.Minute), Event: "order_filled", Instrument: "TSLA", Side: "sell", Qty: 15, Price: 312.75, ClientID: "py-mr-01"},
	{Time: fixtureDay.Add(140 * time.Minute), Event: "order_filled", Instrument: "COIN", Side: "sell", Qty: 12, Price: 271.10, ClientID: "py-pt-01"},
	{Time: fixtureDay.Add(139 * time.Minute), Event: "order_placed", Instrument: "AAPL", Side: "buy", Qty: 18, Price: 229.85, ClientID: "py-pt-01"},
}

func (fixtureReader) RecentOrderEvents(_ context.Context, scope Scope, limit int) ([]OrderEvent, error) {
	inScope := fixtureClientsInScope(scope)
	var out []OrderEvent
	for _, ev := range fixtureEvents {
		if _, ok := inScope[ev.ClientID]; !ok {
			continue
		}
		out = append(out, ev)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (fixtureReader) Infra(context.Context) (InfraStatus, error) {
	return InfraStatus{
		ServerUptime:   3*24*time.Hour + 14*time.Hour + 22*time.Minute,
		DatasourceName: "polygon",
		DatasourceAge:  2 * time.Second,
		IngestPerMin:   7.2,
	}, nil
}

// --- scope helpers over the fixture fleet ------------------------------------

func fixtureClientsInScope(scope Scope) map[string]struct{} {
	out := map[string]struct{}{}
	for _, row := range fixtureFleet {
		if scope.Matches(row) {
			out[row.ClientID] = struct{}{}
		}
	}
	return out
}

func fixtureSymbolsInScope(scope Scope) map[string]struct{} {
	out := map[string]struct{}{}
	for _, row := range fixtureFleet {
		if !scope.Matches(row) {
			continue
		}
		for _, s := range row.Symbols {
			out[s] = struct{}{}
		}
	}
	return out
}

// fixtureScopeShare is the fraction of order flow the in-scope strategies
// represent (deterministic: proportional to their filled counts).
func fixtureScopeShare(scope Scope) float64 {
	if !scope.Active() {
		return 1
	}
	total, in := 0, 0
	for _, row := range fixtureFleet {
		total += row.Filled
		if scope.Matches(row) {
			in += row.Filled
		}
	}
	if total == 0 {
		return 1
	}
	return float64(in) / float64(total)
}
