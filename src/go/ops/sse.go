package ops

import (
	"fmt"
	"net/http"
	"time"

	"github.com/jiaming2012/slack-trading/src/go/telemetry"
)

// sseKeepAlive spaces the comment frames that keep intermediaries from
// timing out an idle stream.
const sseKeepAlive = 30 * time.Second

// events is GET /ops/events: a thin adapter over telemetry.Pulse.Subscribe.
// One named SSE event per PulseEvent topic (the htmx SSE extension maps them
// to `sse:<topic>` triggers), keepalive comments while idle, and cleanup on
// client disconnect via the request context. With a nil pulse (fixture mode
// without telemetry) the stream serves keepalives only.
func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	// Subscribe before the first flush: once the client sees headers, it is
	// guaranteed not to miss events. A nil channel (no pulse) blocks forever,
	// leaving only keepalives.
	var events <-chan telemetry.PulseEvent
	if h.pulse != nil {
		events = h.pulse.Subscribe(r.Context())
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	keepAlive := time.NewTicker(sseKeepAlive)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-events:
			if !open {
				return
			}
			fmt.Fprintf(w, "event: %s\ndata: {}\n\n", ev.Topic)
			flusher.Flush()
		case <-keepAlive.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}
