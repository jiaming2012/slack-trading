package ops

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jiaming2012/slack-trading/src/go/ops/views"
)

// present.go maps reader DTOs + scope into the views package's pre-formatted
// view models. All health/rollup/formatting decisions live here so the templ
// components stay presentational and the logic stays unit-testable.

// worstHealth is the KPI rollup rule: the strategy-health value colors by the
// worst state present (any stalled → down, else any stale → warn, else ok).
func worstHealth(rows []StrategyRow) HealthState {
	worst := HealthOK
	for _, r := range rows {
		switch HealthOf(r.HeartbeatAge) {
		case HealthStalled:
			return HealthStalled
		case HealthStale:
			worst = HealthStale
		}
	}
	return worst
}

// healthTextClass maps a health state to the semantic text color class.
func healthTextClass(h HealthState) string {
	switch h {
	case HealthStalled:
		return "text-error"
	case HealthStale:
		return "text-warning"
	default:
		return "text-success"
	}
}

func buildKPIs(rows []StrategyRow, signals []SignalCount, scope Scope) views.KPIRowVM {
	healthy, stale, stalled := 0, 0, 0
	filled, rejects := 0, 0
	for _, r := range rows {
		switch HealthOf(r.HeartbeatAge) {
		case HealthOK:
			healthy++
		case HealthStale:
			stale++
		default:
			stalled++
		}
		filled += r.Filled
		rejects += r.Rejects
	}
	signalTotal := 0
	for _, s := range signals {
		signalTotal += s.Count
	}

	healthSub := "all healthy"
	if stalled > 0 || stale > 0 {
		parts := []string{}
		if stalled > 0 {
			parts = append(parts, fmt.Sprintf("%d stalled", stalled))
		}
		if stale > 0 {
			parts = append(parts, fmt.Sprintf("%d stale", stale))
		}
		healthSub = strings.Join(parts, " · ")
	}

	rejectedClass := "text-dim"
	if rejects > 0 {
		rejectedClass = "text-error"
	}

	return views.KPIRowVM{Cards: []views.KPIVM{
		{
			Label: "Strategy health",
			Value: fmt.Sprintf("%d/%d", healthy, len(rows)),
			Sub:   healthSub,
			Class: healthTextClass(worstHealth(rows)),
		},
		{
			Label: "Orders filled · today",
			Value: strconv.Itoa(filled),
			Sub:   fmt.Sprintf("across %d strategies", len(rows)),
			Class: "text-success",
		},
		{
			Label: "Orders rejected · " + scope.WindowKey,
			Value: strconv.Itoa(rejects),
			Class: rejectedClass,
		},
		{
			Label: "Signals generated · " + scope.WindowKey,
			Value: strconv.Itoa(signalTotal),
			Class: "text-info",
		},
	}}
}

// dotClass renders the handoff status dot: healthy pulses, stalled blinks,
// stale is a static amber dot.
func dotClass(h HealthState) string {
	switch h {
	case HealthStalled:
		return "dot down dot-down"
	case HealthStale:
		return "dot warn"
	default:
		return "dot ok dot-ok"
	}
}

func heartbeatClass(h HealthState) string {
	switch h {
	case HealthStalled:
		return "text-error"
	case HealthStale:
		return "text-warning"
	default:
		return "text-heading"
	}
}

func formatAge(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 120:
		return fmt.Sprintf("%ds ago", s)
	case s < 3600:
		return fmt.Sprintf("%dm ago", s/60)
	default:
		return fmt.Sprintf("%dh %dm ago", s/3600, (s%3600)/60)
	}
}

func formatUptime(d time.Duration) string {
	mins := int(d.Minutes())
	days, hours, m := mins/(24*60), (mins/60)%24, mins%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh %dm", days, hours, m)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, m)
	default:
		return fmt.Sprintf("%dm", m)
	}
}

func buildFleet(all, inScope []StrategyRow, scope Scope) views.FleetVM {
	selected := map[string]bool{}
	for _, id := range scope.Strategies {
		selected[id] = true
	}
	selectedSyms := map[string]bool{}
	for _, s := range scope.Symbols {
		selectedSyms[strings.ToUpper(s)] = true
	}

	rows := make([]views.FleetRowVM, 0, len(inScope))
	for _, r := range inScope {
		h := HealthOf(r.HeartbeatAge)
		rows = append(rows, views.FleetRowVM{
			ClientID:      r.ClientID,
			Strategy:      r.Strategy,
			Type:          r.Type,
			Symbols:       r.Symbols,
			DotClass:      dotClass(h),
			Heartbeat:     formatAge(r.HeartbeatAge),
			HbClass:       heartbeatClass(h),
			CandlesPerMin: strconv.FormatFloat(r.CandlesPerMin, 'f', 1, 64),
			Open:          strconv.Itoa(r.Open),
			Filled:        strconv.Itoa(r.Filled),
			Signals:       strconv.Itoa(r.Signals),
			Rejects:       strconv.Itoa(r.Rejects),
			RejectsHot:    r.Rejects > 0,
			Selected:      selected[r.ClientID],
		})
	}

	// Chips always enumerate the full fleet, so a filtered view can still be
	// widened.
	symSet := map[string]struct{}{}
	strategyChips := make([]views.ChipVM, 0, len(all))
	for _, r := range all {
		for _, s := range r.Symbols {
			symSet[s] = struct{}{}
		}
		strategyChips = append(strategyChips, views.ChipVM{Value: r.ClientID, On: selected[r.ClientID]})
	}
	sort.Slice(strategyChips, func(i, j int) bool { return strategyChips[i].Value < strategyChips[j].Value })
	symbolChips := make([]views.ChipVM, 0, len(symSet))
	for s := range symSet {
		symbolChips = append(symbolChips, views.ChipVM{Value: s, On: selectedSyms[strings.ToUpper(s)]})
	}
	sort.Slice(symbolChips, func(i, j int) bool { return symbolChips[i].Value < symbolChips[j].Value })

	return views.FleetVM{
		Rows:       rows,
		ShowingOf:  fmt.Sprintf("showing %d of %d", len(inScope), len(all)),
		Symbols:    symbolChips,
		Strategies: strategyChips,
		Sort:       scope.SortKey,
		Active:     scope.Active(),
	}
}

func buildOrders(s OrderSeries) views.OrdersVM {
	chart := views.ChartData{
		Placed: make([]views.ChartPoint, 0, len(s.Times)),
		Filled: make([]views.ChartPoint, 0, len(s.Times)),
	}
	placedTotal, filledTotal := 0, 0
	for i, t := range s.Times {
		chart.Placed = append(chart.Placed, views.ChartPoint{Time: t.Unix(), Value: s.Placed[i]})
		chart.Filled = append(chart.Filled, views.ChartPoint{Time: t.Unix(), Value: s.Filled[i]})
		placedTotal, filledTotal = s.Placed[i], s.Filled[i] // cumulative series: last value is the total
	}
	return views.OrdersVM{
		PlacedTotal: strconv.Itoa(placedTotal),
		FilledTotal: strconv.Itoa(filledTotal),
		Chart:       chart,
	}
}

// signalBarColors are the handoff's per-type colors; unknown types fall back
// to the dim bar.
var signalBarColors = map[string]string{
	"covered_call":   "bar-covered_call",
	"mean_reversion": "bar-mean_reversion",
	"momentum":       "bar-momentum",
	"pairs_trade":    "bar-pairs_trade",
}

func buildSignals(counts []SignalCount, rows []StrategyRow, scope Scope) views.SignalsVM {
	// Aggregate per type (multiple strategies can share one).
	byType := map[string]int{}
	for _, c := range counts {
		byType[c.Type] += c.Count
	}
	types := make([]string, 0, len(byType))
	maxCount := 0
	for t, n := range byType {
		types = append(types, t)
		if n > maxCount {
			maxCount = n
		}
	}
	sort.Slice(types, func(i, j int) bool {
		if byType[types[i]] != byType[types[j]] {
			return byType[types[i]] > byType[types[j]]
		}
		return types[i] < types[j]
	})

	bars := make([]views.SignalBarVM, 0, len(types))
	for _, t := range types {
		pct := 0
		if maxCount > 0 {
			pct = byType[t] * 100 / maxCount
		}
		color, ok := signalBarColors[t]
		if !ok {
			color = "bar-other"
		}
		bars = append(bars, views.SignalBarVM{
			Label:      t,
			Count:      strconv.Itoa(byType[t]),
			WidthStyle: fmt.Sprintf("width:%d%%", pct),
			ColorClass: color,
		})
	}

	rejects := 0
	for _, r := range rows {
		rejects += r.Rejects
	}
	rejectedClass := "text-dim"
	if rejects > 0 {
		rejectedClass = "text-error"
	}
	return views.SignalsVM{
		Window:        scope.WindowKey,
		Rejected:      strconv.Itoa(rejects),
		RejectedClass: rejectedClass,
		Bars:          bars,
	}
}

// sparkPoints normalizes the spark values into a 120x28 viewBox polyline with
// 2px vertical padding. A flat series renders as a midline.
func sparkPoints(vals []float64) string {
	if len(vals) == 0 {
		return ""
	}
	minV, maxV := vals[0], vals[0]
	for _, v := range vals {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	const w, h, pad = 120.0, 28.0, 2.0
	step := w
	if len(vals) > 1 {
		step = w / float64(len(vals)-1)
	}
	var b strings.Builder
	for i, v := range vals {
		y := h / 2
		if maxV > minV {
			y = (h - pad) - (v-minV)/(maxV-minV)*(h-2*pad)
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.1f,%.1f", float64(i)*step, y)
	}
	return b.String()
}

func buildCandles(stats []CandleStat) views.CandlesVM {
	rows := make([]views.CandleRowVM, 0, len(stats))
	for _, c := range stats {
		rows = append(rows, views.CandleRowVM{
			Symbol: c.Symbol,
			Period: c.Period,
			Points: sparkPoints(c.Spark),
			PerMin: strconv.FormatFloat(c.PerMin, 'f', 1, 64),
			Total:  formatThousands(c.Total),
		})
	}
	return views.CandlesVM{Rows: rows}
}

func formatThousands(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	lead := len(s) % 3
	if lead > 0 {
		b.WriteString(s[:lead])
	}
	for i := lead; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func eventBadge(event string) (label, class string) {
	switch event {
	case "order_filled":
		return "filled", "ev-filled"
	case "order_rejected":
		return "rejected", "ev-rejected"
	default:
		return "placed", "ev-placed"
	}
}

func sideClass(side string) string {
	switch side {
	case "buy", "sell_to_open", "buy_to_open":
		return "sideup"
	default:
		return "sidedown"
	}
}

func buildEvents(events []OrderEvent) views.EventsVM {
	rows := make([]views.EventRowVM, 0, len(events))
	for _, ev := range events {
		badge, badgeClass := eventBadge(ev.Event)
		rows = append(rows, views.EventRowVM{
			Time:       ev.Time.Format("15:04:05"),
			Badge:      badge,
			BadgeClass: badgeClass,
			Instrument: ev.Instrument,
			Side:       ev.Side,
			SideClass:  sideClass(ev.Side),
			Qty:        strconv.FormatFloat(ev.Qty, 'f', -1, 64),
			Price:      strconv.FormatFloat(ev.Price, 'f', 2, 64),
			ClientID:   ev.ClientID,
		})
	}
	return views.EventsVM{Rows: rows}
}

func buildInfra(v InfraStatus) views.InfraVM {
	return views.InfraVM{
		Uptime:        formatUptime(v.ServerUptime),
		Datasource:    v.DatasourceName,
		DatasourceAge: formatAge(v.DatasourceAge),
		IngestPerMin:  strconv.FormatFloat(v.IngestPerMin, 'f', 1, 64),
	}
}
