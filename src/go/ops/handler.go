package ops

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/gorilla/mux"
	log "github.com/sirupsen/logrus"

	"github.com/jiaming2012/slack-trading/src/go/ops/views"
	"github.com/jiaming2012/slack-trading/src/go/telemetry"
)

// recentEventsLimit bounds the recent-order-events feed.
const recentEventsLimit = 12

// Handler serves the Live Ops dashboard: the full page, the per-panel htmx
// fragments, and the SSE push endpoint. It is stateless per request — scope
// comes in as query params, rendered HTML goes out.
type Handler struct {
	reader TelemetryReader
	pulse  *telemetry.Pulse
}

// SetupHandler mounts the dashboard on the given subrouter (mounted at /ops
// from cmd/main.go, mirroring the *api.SetupHandler convention). pulse may be
// nil (fixture mode without telemetry): the SSE endpoint then serves
// keepalives only and panels fall back to the 60s poll.
func SetupHandler(router *mux.Router, reader TelemetryReader, pulse *telemetry.Pulse) {
	h := &Handler{reader: reader, pulse: pulse}
	router.HandleFunc("", h.page).Methods("GET")
	router.HandleFunc("/", h.page).Methods("GET")
	router.HandleFunc("/events", h.events).Methods("GET")
	router.HandleFunc("/fragments/fleet", h.fragFleet).Methods("GET")
	router.HandleFunc("/fragments/kpis", h.fragKPIs).Methods("GET")
	router.HandleFunc("/fragments/orders-chart", h.fragOrdersChart).Methods("GET")
	router.HandleFunc("/fragments/signals", h.fragSignals).Methods("GET")
	router.HandleFunc("/fragments/candles", h.fragCandles).Methods("GET")
	router.HandleFunc("/fragments/events", h.fragEvents).Methods("GET")
}

func (h *Handler) render(w http.ResponseWriter, r *http.Request, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := c.Render(r.Context(), w); err != nil {
		log.Errorf("ops: render failed: %v", err)
	}
}

func (h *Handler) fail(w http.ResponseWriter, what string, err error) {
	log.Errorf("ops: %s: %v", what, err)
	http.Error(w, "telemetry read failed", http.StatusInternalServerError)
}

// scopedFleet fetches the fleet once and returns (all rows, rows in scope).
func (h *Handler) scopedFleet(r *http.Request, scope Scope) (all, inScope []StrategyRow, err error) {
	snap, err := h.reader.Fleet(r.Context(), scope)
	if err != nil {
		return nil, nil, err
	}
	return snap.Rows, scope.FilterRows(snap.Rows), nil
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	ctx := r.Context()

	all, inScope, err := h.scopedFleet(r, scope)
	if err != nil {
		h.fail(w, "fleet", err)
		return
	}
	series, err := h.reader.OrderSeries(ctx, scope)
	if err != nil {
		h.fail(w, "order series", err)
		return
	}
	signals, err := h.reader.SignalCounts(ctx, scope)
	if err != nil {
		h.fail(w, "signal counts", err)
		return
	}
	candles, err := h.reader.CandleStats(ctx, scope)
	if err != nil {
		h.fail(w, "candle stats", err)
		return
	}
	events, err := h.reader.RecentOrderEvents(ctx, scope, recentEventsLimit)
	if err != nil {
		h.fail(w, "order events", err)
		return
	}
	infra, err := h.reader.Infra(ctx)
	if err != nil {
		h.fail(w, "infra status", err)
		return
	}

	d := views.PageData{
		Initial: views.InitialState{
			Symbols:    append([]string{}, scope.Symbols...),
			Strategies: append([]string{}, scope.Strategies...),
			Window:     scope.WindowKey,
			Sort:       scope.SortKey,
		},
		SymbolsCSV:    scope.Query().Get("symbols"),
		StrategiesCSV: scope.Query().Get("strategies"),
		Window:        scope.WindowKey,
		Sort:          scope.SortKey,
		Infra:         buildInfra(infra),
		KPIs:          buildKPIs(inScope, signals, scope),
		Fleet:         buildFleet(all, inScope, scope),
		Orders:        buildOrders(series),
		Signals:       buildSignals(signals, inScope, scope),
		Candles:       buildCandles(candles),
		Events:        buildEvents(events),
	}
	h.render(w, r, views.Page(d))
}

func (h *Handler) fragFleet(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	all, inScope, err := h.scopedFleet(r, scope)
	if err != nil {
		h.fail(w, "fleet", err)
		return
	}
	h.render(w, r, views.FleetPanel(buildFleet(all, inScope, scope)))
}

func (h *Handler) fragKPIs(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	_, inScope, err := h.scopedFleet(r, scope)
	if err != nil {
		h.fail(w, "fleet", err)
		return
	}
	signals, err := h.reader.SignalCounts(r.Context(), scope)
	if err != nil {
		h.fail(w, "signal counts", err)
		return
	}
	h.render(w, r, views.KPIRow(buildKPIs(inScope, signals, scope)))
}

func (h *Handler) fragOrdersChart(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	series, err := h.reader.OrderSeries(r.Context(), scope)
	if err != nil {
		h.fail(w, "order series", err)
		return
	}
	h.render(w, r, views.OrdersPanel(buildOrders(series)))
}

func (h *Handler) fragSignals(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	_, inScope, err := h.scopedFleet(r, scope)
	if err != nil {
		h.fail(w, "fleet", err)
		return
	}
	signals, err := h.reader.SignalCounts(r.Context(), scope)
	if err != nil {
		h.fail(w, "signal counts", err)
		return
	}
	h.render(w, r, views.SignalsPanel(buildSignals(signals, inScope, scope)))
}

func (h *Handler) fragCandles(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	candles, err := h.reader.CandleStats(r.Context(), scope)
	if err != nil {
		h.fail(w, "candle stats", err)
		return
	}
	h.render(w, r, views.CandlesPanel(buildCandles(candles)))
}

func (h *Handler) fragEvents(w http.ResponseWriter, r *http.Request) {
	scope := ParseScope(r.URL.Query())
	events, err := h.reader.RecentOrderEvents(r.Context(), scope, recentEventsLimit)
	if err != nil {
		h.fail(w, "order events", err)
		return
	}
	h.render(w, r, views.EventsPanel(buildEvents(events)))
}
