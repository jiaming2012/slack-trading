package ops

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"

	"github.com/jiaming2012/slack-trading/src/go/telemetry"
)

// okFlusher satisfies Pulse's flusher seam: every flush commits immediately,
// so events flow with real timers (debounce is 250ms — well under the test
// budget).
type okFlusher struct{}

func (okFlusher) FlushOnce(context.Context) bool { return true }

func TestSSEDeliversOrdersEventFromRegistryWrite(t *testing.T) {
	reg := telemetry.NewRegistry()
	pulse := telemetry.NewPulse(okFlusher{})
	reg.SetWriteHook(pulse.Observe)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pulse.Run(ctx)

	router := mux.NewRouter()
	SetupHandler(router.PathPrefix("/ops").Subrouter(), NewFixtureReader(), pulse)
	srv := httptest.NewServer(router)
	defer srv.Close()

	reqCtx, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/ops/events", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")

	// Headers received ⇒ the handler has subscribed (it subscribes before the
	// first flush), so this write cannot be missed.
	reg.AddCounter("grodt.orders.placed", telemetry.Attrs{}, 1)

	scanner := bufio.NewScanner(resp.Body)
	var frames []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			frames = append(frames, line)
		}
		if line == "event: orders" {
			return // the flush-then-push pipeline delivered the topic
		}
	}
	t.Fatalf("no `event: orders` frame before stream end; saw: %v", frames)
}

func TestSSENilPulseServesKeepalivesOnly(t *testing.T) {
	router := mux.NewRouter()
	SetupHandler(router.PathPrefix("/ops").Subrouter(), NewFixtureReader(), nil)
	srv := httptest.NewServer(router)
	defer srv.Close()

	reqCtx, reqCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/ops/events", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")

	// The stream opens with a comment frame even without a pulse.
	scanner := bufio.NewScanner(resp.Body)
	require.True(t, scanner.Scan())
	require.Equal(t, ": connected", scanner.Text())
}
