package telemetry

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	log "github.com/sirupsen/logrus"
)

// Ingest is the HTTP surface for out-of-process producers (Python clients).
// It feeds the same registry as in-process recording — one write pipeline.
// The contract is deliberately remote-stable: if the telemetry module is ever
// extracted to its own server, clients only change the base URL.
//
//	POST /telemetry/v1/metrics
//	{"points": [
//	  {"name": "grodt.signals.generated", "kind": "counter", "labels": {"signal_type": "covered_call"}, "value": 1},
//	  {"kind": "heartbeat", "labels": {"source": "python-client", "client_id": "py-cc-01", "strategy": "OptionsStrategyBasic"}}
//	]}
//
// Invalid points are rejected individually — one bad label never drops a
// heartbeat riding in the same batch.

// IngestPoint is one point in an ingest batch.
type IngestPoint struct {
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Labels    map[string]string `json:"labels"`
	Value     float64           `json:"value"`
	Timestamp string            `json:"timestamp,omitempty"` // RFC3339; empty means now
}

type ingestRequest struct {
	Points []IngestPoint `json:"points"`
}

// IngestRejection reports one rejected point and why.
type IngestRejection struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

type ingestResponse struct {
	Accepted int               `json:"accepted"`
	Rejected []IngestRejection `json:"rejected"`
}

// KindHeartbeat marks an ingest point as a heartbeat (last-seen upsert
// rather than a metric sample).
const KindHeartbeat = "heartbeat"

// IngestHandler returns the handler for POST /telemetry/v1/metrics.
func (m *Module) IngestHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req ingestRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, fmt.Sprintf("malformed body: %v", err), http.StatusBadRequest)
			return
		}

		resp := ingestResponse{Rejected: []IngestRejection{}}
		for i, p := range req.Points {
			if reason := m.ingestPoint(p); reason != "" {
				resp.Rejected = append(resp.Rejected, IngestRejection{Index: i, Reason: reason})
			} else {
				resp.Accepted++
			}
		}
		if len(resp.Rejected) > 0 {
			log.Warnf("telemetry ingest: rejected %d/%d points (first: %s)", len(resp.Rejected), len(req.Points), resp.Rejected[0].Reason)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			log.Errorf("telemetry ingest: encode response: %v", err)
		}
	}
}

// ingestPoint validates and records one point, returning a rejection reason
// or "" on success.
func (m *Module) ingestPoint(p IngestPoint) string {
	at := time.Time{}
	if p.Timestamp != "" {
		parsed, err := time.Parse(time.RFC3339, p.Timestamp)
		if err != nil {
			return fmt.Sprintf("invalid timestamp %q: not RFC3339", p.Timestamp)
		}
		at = parsed
	}

	switch p.Kind {
	case KindHeartbeat:
		source := p.Labels["source"]
		if source == "" {
			return "heartbeat requires labels.source"
		}
		m.Reg.RecordHeartbeatAt(source, p.Labels["client_id"], p.Labels["strategy"], at)
		return ""
	case KindCounter:
		if p.Name == "" {
			return "counter requires a metric name"
		}
		if p.Value < 0 {
			return fmt.Sprintf("counter %s: negative delta %v", p.Name, p.Value)
		}
		m.Reg.AddCounter(p.Name, p.Labels, p.Value)
		return ""
	case KindGauge:
		if p.Name == "" {
			return "gauge requires a metric name"
		}
		m.Reg.SetGauge(p.Name, p.Labels, p.Value)
		return ""
	default:
		return fmt.Sprintf("unknown kind %q (want counter, gauge, or heartbeat)", p.Kind)
	}
}
