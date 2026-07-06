package ops

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func newTestRouter(t *testing.T) *mux.Router {
	t.Helper()
	router := mux.NewRouter()
	SetupHandler(router.PathPrefix("/ops").Subrouter(), NewFixtureReader(), nil)
	return router
}

func get(t *testing.T, router *mux.Router, target string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, rec.Body.String()
}

func TestFullPageRendersAllPanels(t *testing.T) {
	router := newTestRouter(t)
	rec, body := get(t, router, "/ops")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/html")

	for _, want := range []string{
		"GRODT",
		"Strategies",
		"Orders placed vs filled",
		"Signals by signal_type",
		"Candles processed",
		"Recent order events",
		"Strategy health",
		"go server",
		"candles/min",
		`sse-connect="/ops/events"`,
		`id="orders-chart-data"`,
	} {
		require.Contains(t, body, want)
	}

	// Default state: window 1h, sort heartbeat, no filters → all 4 strategies.
	require.Regexp(t, regexp.MustCompile(`class="segbtn on"[^>]*>1h</button>`), body)
	require.Contains(t, body, "showing 4 of 4")
	require.NotContains(t, body, "fchip on") // no active chips without filters
}

func TestFleetFragmentScopedBySymbol(t *testing.T) {
	router := newTestRouter(t)
	rec, body := get(t, router, "/ops/fragments/fleet?symbols=AAPL")
	require.Equal(t, http.StatusOK, rec.Code)

	// Panel-only markup: no full-page chrome.
	require.NotContains(t, body, "<html")
	require.NotContains(t, body, "<head")

	// AAPL is traded by py-cc-01 and py-pt-01; py-mr-01 (COIN, TSLA) is out.
	require.Contains(t, body, `>py-cc-01</td>`)
	require.Contains(t, body, `>py-pt-01</td>`)
	require.NotContains(t, body, `>py-mr-01</td>`)
	require.Contains(t, body, "showing 2 of 4")

	// Chips still enumerate the full fleet so scope can be widened.
	require.Contains(t, body, `>py-mr-01</button>`)
	// Clear control appears once a filter is active.
	require.Contains(t, body, "clearbtn")
}

func TestFleetFragmentSort(t *testing.T) {
	router := newTestRouter(t)
	_, body := get(t, router, "/ops/fragments/fleet?sort=hb")
	// Default heartbeat sort floats the sick strategy (py-mo-01, 95s) first.
	first := strings.Index(body, `>py-mo-01</td>`)
	second := strings.Index(body, `>py-mr-01</td>`)
	require.Greater(t, first, 0)
	require.Greater(t, second, first)
	// Stale row renders an amber (warn) dot and heartbeat cell.
	require.Contains(t, body, `class="dot warn"`)
	require.Regexp(t, regexp.MustCompile(`class="num text-warning">95s ago</td>`), body)
}

func TestKPIFragmentWorstStateRollup(t *testing.T) {
	router := newTestRouter(t)
	rec, body := get(t, router, "/ops/fragments/kpis?strategies=py-mo-01")
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, body, "<html")
	// py-mo-01 is 95s stale: 0 healthy of 1, amber value.
	require.Contains(t, body, `class="kpivalue text-warning">0/1</div>`)
	// Its 1 reject shows red.
	require.Contains(t, body, `class="kpivalue text-error">1</div>`)
}

func TestOrdersChartFragmentDataIsland(t *testing.T) {
	router := newTestRouter(t)
	rec, body := get(t, router, "/ops/fragments/orders-chart?window=1h")
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, body, "<html")
	require.Contains(t, body, `id="orders-chart-data"`)
	require.Contains(t, body, "application/json")
	require.Contains(t, body, `"placed":[{"time":`)
	require.Contains(t, body, `id="orders-chart"`)
	require.Contains(t, body, "hx-preserve")
}

func TestSignalsFragmentScoped(t *testing.T) {
	router := newTestRouter(t)
	_, body := get(t, router, "/ops/fragments/signals?symbols=COIN&window=1h")
	require.NotContains(t, body, "<html")
	// COIN is traded by py-mr-01 (mean_reversion) and py-pt-01 (pairs_trade).
	require.Contains(t, body, "mean_reversion")
	require.Contains(t, body, "pairs_trade")
	require.NotContains(t, body, "covered_call")
	require.NotContains(t, body, "momentum")
	require.Contains(t, body, "Orders rejected &middot; 1h")
}

func TestCandlesFragmentScoped(t *testing.T) {
	router := newTestRouter(t)
	_, body := get(t, router, "/ops/fragments/candles?strategies=py-cc-01")
	require.NotContains(t, body, "<html")
	// py-cc-01 trades AAPL and NVDA only.
	require.Contains(t, body, "AAPL")
	require.Contains(t, body, "NVDA")
	require.NotContains(t, body, "COIN")
	require.NotContains(t, body, "TSLA")
	require.Contains(t, body, "<polyline points=")
}

func TestEventsFragmentScoped(t *testing.T) {
	router := newTestRouter(t)
	_, body := get(t, router, "/ops/fragments/events?symbols=AAPL")
	require.NotContains(t, body, "<html")
	require.Contains(t, body, "py-cc-01")
	require.Contains(t, body, "py-pt-01")
	require.NotContains(t, body, "py-mr-01")
	require.Contains(t, body, `class="ev ev-filled"`)
	require.Contains(t, body, `class="ev ev-placed"`)
	// The only rejected fixture event belongs to py-mo-01, which is out of scope.
	require.NotContains(t, body, `class="ev ev-rejected"`)
	require.Contains(t, body, `class="font-mono sideup"`)  // buy / sell_to_open
	require.Contains(t, body, `class="font-mono sidedown"`) // sell
}

func TestDeepLinkReproducesState(t *testing.T) {
	router := newTestRouter(t)
	rec, body := get(t, router, "/ops?symbols=AAPL&strategies=py-cc-01&window=4h")
	require.Equal(t, http.StatusOK, rec.Code)

	// Chips render active server-side.
	require.Contains(t, body, `class="fchip on">AAPL</button>`)
	require.Contains(t, body, `class="fchip on">py-cc-01</button>`)
	// Window 4h selected in the segmented control.
	require.Regexp(t, regexp.MustCompile(`class="segbtn on"[^>]*>4h</button>`), body)
	// Intersection: only py-cc-01 remains a table row (py-pt-01 trades AAPL
	// but is filtered out by the strategy dimension).
	require.Contains(t, body, `>py-cc-01</td>`)
	require.NotContains(t, body, `>py-pt-01</td>`)
	require.Contains(t, body, "showing 1 of 4")
	// The Alpine boot island carries the same state.
	require.Contains(t, body, `"symbols":["AAPL"]`)
	require.Contains(t, body, `"strategies":["py-cc-01"]`)
	require.Contains(t, body, `"window":"4h"`)
}
