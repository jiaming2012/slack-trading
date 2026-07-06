package ops

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jiaming2012/slack-trading/src/go/telemetry"
)

// OrderEventSource supplies the recent-order-events panel. Telemetry stores
// counters, not per-order detail, so this comes from the trading side; the
// production adapter wraps IDatabaseService.GetOrdersByClientId.
type OrderEventSource interface {
	RecentOrderEvents(ctx context.Context, clientIDs []string, limit int) ([]OrderEvent, error)
}

// postgresReader is the real TelemetryReader adapter: panel DTOs assembled
// from the telemetry module's read functions (never SQL — the store owns its
// schema) plus an OrderEventSource for order detail.
type postgresReader struct {
	store   *telemetry.Store
	events  OrderEventSource
	started time.Time
}

// NewPostgresReader binds the dashboard to the telemetry store. events may
// be nil (the events panel renders empty). started feeds the uptime figure
// when the uptime gauge has not been flushed yet.
func NewPostgresReader(store *telemetry.Store, events OrderEventSource, started time.Time) TelemetryReader {
	return &postgresReader{store: store, events: events, started: started}
}

// windowDuration resolves the scope window to a trailing duration; "today"
// is since local midnight.
func windowDuration(scope Scope) time.Duration {
	if scope.WindowKey == "today" {
		now := time.Now()
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return now.Sub(midnight)
	}
	return scope.Window()
}

func todayWindow() time.Duration {
	return windowDuration(Scope{WindowKey: "today"})
}

func (r *postgresReader) Fleet(ctx context.Context, scope Scope) (FleetSnapshot, error) {
	return r.fleet(ctx, scope)
}

// fleet assembles the strategy rows. Known gap (documented in tasks.md):
// per-strategy open-order counts are not in telemetry yet, so Open stays 0
// in postgres mode.
func (r *postgresReader) fleet(ctx context.Context, scope Scope) (FleetSnapshot, error) {
	hbs, err := r.store.FleetHeartbeats(ctx)
	if err != nil {
		return FleetSnapshot{}, err
	}

	window := windowDuration(scope)
	filledToday := r.totalsByClient(ctx, telemetry.MetricOrdersFilled, todayWindow())
	rejects := r.totalsByClient(ctx, telemetry.MetricOrdersRejected, window)
	signals := r.totalsByClient(ctx, telemetry.MetricSignalsGenerated, window)
	candles5m := r.totalsByClient(ctx, telemetry.MetricCandlesProcessed, 5*time.Minute)
	symbolsByClient := r.symbolsByClient(ctx)
	typeByClient := r.dominantTypeByClient(ctx)

	var rows []StrategyRow
	for _, hb := range hbs {
		if hb.Source != "python-client" {
			continue
		}
		rows = append(rows, StrategyRow{
			ClientID:      hb.ClientID,
			Strategy:      hb.Strategy,
			Type:          typeByClient[hb.ClientID],
			Symbols:       symbolsByClient[hb.ClientID],
			HeartbeatAge:  hb.Age,
			CandlesPerMin: candles5m[hb.ClientID] / 5,
			Filled:        int(filledToday[hb.ClientID]),
			Signals:       int(signals[hb.ClientID]),
			Rejects:       int(rejects[hb.ClientID]),
		})
	}
	return FleetSnapshot{Rows: rows}, nil
}

func (r *postgresReader) OrderSeries(ctx context.Context, scope Scope) (OrderSeries, error) {
	clients := r.clientsInScope(ctx, scope)
	window := todayWindow()
	const bucket = 15 * time.Minute

	placed, err := r.store.SeriesBucketsWhere(ctx, telemetry.MetricOrdersPlaced, window, bucket, "client_id", clients)
	if err != nil {
		return OrderSeries{}, err
	}
	filled, err := r.store.SeriesBucketsWhere(ctx, telemetry.MetricOrdersFilled, window, bucket, "client_id", clients)
	if err != nil {
		return OrderSeries{}, err
	}

	// Merge the two bucket sets onto one cumulative timeline.
	times := map[time.Time]struct{}{}
	pm := map[time.Time]float64{}
	fm := map[time.Time]float64{}
	for _, b := range placed {
		times[b.Start] = struct{}{}
		pm[b.Start] = b.Value
	}
	for _, b := range filled {
		times[b.Start] = struct{}{}
		fm[b.Start] = b.Value
	}
	ordered := make([]time.Time, 0, len(times))
	for t := range times {
		ordered = append(ordered, t)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Before(ordered[j]) })

	var s OrderSeries
	var cp, cf int
	for _, t := range ordered {
		cp += int(pm[t])
		cf += int(fm[t])
		s.Times = append(s.Times, t)
		s.Placed = append(s.Placed, cp)
		s.Filled = append(s.Filled, cf)
	}
	return s, nil
}

func (r *postgresReader) SignalCounts(ctx context.Context, scope Scope) ([]SignalCount, error) {
	totals, err := r.store.WindowedTotalsByLabels(ctx, telemetry.MetricSignalsGenerated, windowDuration(scope), []string{"signal_type", "client_id"})
	if err != nil {
		return nil, err
	}
	inScope := toSet(r.clientsInScope(ctx, scope))

	byType := map[string]int{}
	for _, t := range totals {
		if len(inScope) > 0 {
			if _, ok := inScope[t.Labels["client_id"]]; !ok {
				continue
			}
		}
		name := t.Labels["signal_type"]
		if name == "" {
			name = "unknown"
		}
		byType[name] += int(t.Value)
	}

	out := make([]SignalCount, 0, len(byType))
	for name, count := range byType {
		out = append(out, SignalCount{Type: name, Count: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out, nil
}

func (r *postgresReader) CandleStats(ctx context.Context, scope Scope) ([]CandleStat, error) {
	totals, err := r.store.WindowedTotalsByLabels(ctx, telemetry.MetricCandlesProcessed, todayWindow(), []string{"symbol", "client_id"})
	if err != nil {
		return nil, err
	}
	inScope := toSet(r.clientsInScope(ctx, scope))

	bySymbol := map[string]int{}
	for _, t := range totals {
		sym := t.Labels["symbol"]
		if sym == "" {
			continue
		}
		if len(inScope) > 0 {
			if _, ok := inScope[t.Labels["client_id"]]; !ok {
				continue
			}
		}
		if len(scope.Symbols) > 0 && !containsFold(scope.Symbols, sym) {
			continue
		}
		bySymbol[sym] += int(t.Value)
	}

	symbols := make([]string, 0, len(bySymbol))
	for s := range bySymbol {
		symbols = append(symbols, s)
	}
	sort.Strings(symbols)

	var out []CandleStat
	for _, sym := range symbols {
		spark := r.sparkFor(ctx, sym)
		perMin := 0.0
		if n := len(spark); n > 0 {
			perMin = spark[n-1] / 5
		}
		// Live candle repositories are 1-minute; telemetry carries no
		// period label (documented gap — extend labels if mixed periods
		// ever feed live telemetry).
		out = append(out, CandleStat{Symbol: sym, Period: "1m", PerMin: perMin, Total: bySymbol[sym], Spark: spark})
	}
	return out, nil
}

func (r *postgresReader) RecentOrderEvents(ctx context.Context, scope Scope, limit int) ([]OrderEvent, error) {
	if r.events == nil {
		return nil, nil
	}
	clients := r.clientsInScope(ctx, scope)
	if len(clients) == 0 {
		// Unscoped: enumerate the whole fleet — the adapter needs concrete
		// client IDs to query by.
		snap, err := r.fleet(ctx, scope)
		if err != nil {
			return nil, err
		}
		for _, row := range snap.Rows {
			clients = append(clients, row.ClientID)
		}
	}
	return r.events.RecentOrderEvents(ctx, clients, limit)
}

func (r *postgresReader) Infra(ctx context.Context) (InfraStatus, error) {
	status := InfraStatus{ServerUptime: time.Since(r.started), DatasourceName: "—"}

	if gauges, err := r.store.LatestGauges(ctx, telemetry.MetricUptimeSeconds); err == nil {
		for _, g := range gauges {
			if d := time.Duration(g.Value) * time.Second; d > status.ServerUptime {
				status.ServerUptime = d
			}
		}
	}

	if hbs, err := r.store.FleetHeartbeats(ctx); err == nil {
		for _, hb := range hbs {
			if strings.HasPrefix(hb.Source, "datasource:") {
				status.DatasourceName = strings.TrimPrefix(hb.Source, "datasource:")
				status.DatasourceAge = hb.Age
				break
			}
		}
	}

	if totals, err := r.store.WindowedTotals(ctx, telemetry.MetricCandlesProcessed, 5*time.Minute, ""); err == nil {
		var sum float64
		for _, v := range totals {
			sum += v
		}
		status.IngestPerMin = sum / 5
	}
	return status, nil
}

// --- helpers -----------------------------------------------------------------

func (r *postgresReader) totalsByClient(ctx context.Context, metric string, window time.Duration) map[string]float64 {
	out := map[string]float64{}
	totals, err := r.store.WindowedTotalsByLabels(ctx, metric, window, []string{"client_id"})
	if err != nil {
		return out
	}
	for _, t := range totals {
		out[t.Labels["client_id"]] += t.Value
	}
	return out
}

func (r *postgresReader) symbolsByClient(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	totals, err := r.store.WindowedTotalsByLabels(ctx, telemetry.MetricCandlesProcessed, todayWindow(), []string{"client_id", "symbol"})
	if err != nil {
		return out
	}
	seen := map[string]map[string]struct{}{}
	for _, t := range totals {
		client, sym := t.Labels["client_id"], t.Labels["symbol"]
		if client == "" || sym == "" {
			continue
		}
		if seen[client] == nil {
			seen[client] = map[string]struct{}{}
		}
		if _, dup := seen[client][sym]; !dup {
			seen[client][sym] = struct{}{}
			out[client] = append(out[client], sym)
		}
	}
	for _, syms := range out {
		sort.Strings(syms)
	}
	return out
}

func (r *postgresReader) dominantTypeByClient(ctx context.Context) map[string]string {
	best := map[string]float64{}
	out := map[string]string{}
	totals, err := r.store.WindowedTotalsByLabels(ctx, telemetry.MetricSignalsGenerated, todayWindow(), []string{"client_id", "signal_type"})
	if err != nil {
		return out
	}
	for _, t := range totals {
		client := t.Labels["client_id"]
		if client == "" || t.Labels["signal_type"] == "" {
			continue
		}
		if t.Value > best[client] {
			best[client] = t.Value
			out[client] = t.Labels["signal_type"]
		}
	}
	return out
}

// clientsInScope resolves the scope's filters to client IDs via the fleet
// (symbol filters narrow through which clients trade those symbols, since
// order metrics carry client_id but not symbol). Empty result with no
// filters means "no restriction".
func (r *postgresReader) clientsInScope(ctx context.Context, scope Scope) []string {
	if !scope.Active() {
		return nil
	}
	snap, err := r.fleet(ctx, scope)
	if err != nil {
		return nil
	}
	var out []string
	for _, row := range snap.Rows {
		if scope.Matches(row) {
			out = append(out, row.ClientID)
		}
	}
	return out
}

func (r *postgresReader) sparkFor(ctx context.Context, symbol string) []float64 {
	buckets, err := r.store.SeriesBucketsWhere(ctx, telemetry.MetricCandlesProcessed, time.Hour, 5*time.Minute, "symbol", []string{symbol})
	if err != nil {
		return nil
	}
	out := make([]float64, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, b.Value)
	}
	return out
}

func toSet(list []string) map[string]struct{} {
	out := make(map[string]struct{}, len(list))
	for _, v := range list {
		out[v] = struct{}{}
	}
	return out
}

func containsFold(list []string, v string) bool {
	for _, item := range list {
		if strings.EqualFold(item, v) {
			return true
		}
	}
	return false
}
