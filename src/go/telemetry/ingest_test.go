package telemetry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestModule() *Module {
	reg := NewRegistry()
	return &Module{Reg: reg}
}

func postIngest(t *testing.T, m *Module, body string) (*httptest.ResponseRecorder, ingestResponse) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/telemetry/v1/metrics", strings.NewReader(body))
	rec := httptest.NewRecorder()
	m.IngestHandler()(rec, req)

	var resp ingestResponse
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	}
	return rec, resp
}

func TestIngestBatchWithOneMalformedPoint(t *testing.T) {
	// Spec scenario: 10 points, one missing its metric name — 9 accepted,
	// the rejection identifies the bad point and reason.
	m := newTestModule()

	points := make([]string, 0, 10)
	for i := 0; i < 9; i++ {
		points = append(points, `{"name":"grodt.signals.generated","kind":"counter","labels":{"signal_type":"covered_call"},"value":1}`)
	}
	points = append(points, `{"kind":"counter","value":1}`) // missing name, index 9

	rec, resp := postIngest(t, m, `{"points":[`+strings.Join(points, ",")+`]}`)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 9, resp.Accepted)
	require.Len(t, resp.Rejected, 1)
	assert.Equal(t, 9, resp.Rejected[0].Index)
	assert.Contains(t, resp.Rejected[0].Reason, "metric name")

	pts, _ := m.Reg.Snapshot(time.Now())
	require.Len(t, pts, 1)
	assert.Equal(t, float64(9), pts[0].Value)
}

func TestIngestHeartbeatUpsertsRegistry(t *testing.T) {
	m := newTestModule()

	rec, resp := postIngest(t, m, `{"points":[
        {"kind":"heartbeat","labels":{"source":"python-client","client_id":"py-cc-01","strategy":"OptionsStrategyBasic"}},
        {"kind":"heartbeat","labels":{"source":"datasource:polygon"}},
        {"kind":"heartbeat","labels":{"client_id":"missing-source"}}
    ]}`)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 2, resp.Accepted)
	require.Len(t, resp.Rejected, 1)
	assert.Contains(t, resp.Rejected[0].Reason, "labels.source")

	_, hbs := m.Reg.Snapshot(time.Now())
	require.Len(t, hbs, 2)
}

func TestIngestRejectsBadKindTimestampAndNegativeCounter(t *testing.T) {
	m := newTestModule()

	_, resp := postIngest(t, m, `{"points":[
        {"name":"m","kind":"histogram","value":1},
        {"name":"m","kind":"counter","value":1,"timestamp":"yesterday"},
        {"name":"m","kind":"counter","value":-5},
        {"name":"m","kind":"gauge","value":-5}
    ]}`)

	assert.Equal(t, 1, resp.Accepted, "gauge with negative value is legal")
	require.Len(t, resp.Rejected, 3)
	assert.Contains(t, resp.Rejected[0].Reason, "unknown kind")
	assert.Contains(t, resp.Rejected[1].Reason, "RFC3339")
	assert.Contains(t, resp.Rejected[2].Reason, "negative delta")
}

func TestIngestMalformedBodyAndMethod(t *testing.T) {
	m := newTestModule()

	rec, _ := postIngest(t, m, `{not json`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	req := httptest.NewRequest(http.MethodGet, "/telemetry/v1/metrics", nil)
	rec2 := httptest.NewRecorder()
	m.IngestHandler()(rec2, req)
	assert.Equal(t, http.StatusMethodNotAllowed, rec2.Code)
}

func TestIngestHeartbeatHonorsExplicitTimestamp(t *testing.T) {
	m := newTestModule()
	at := time.Now().Add(-90 * time.Second).UTC().Truncate(time.Second)

	_, resp := postIngest(t, m, `{"points":[{"kind":"heartbeat","labels":{"source":"python-client","client_id":"py-mr-01"},"timestamp":"`+at.Format(time.RFC3339)+`"}]}`)
	assert.Equal(t, 1, resp.Accepted)

	_, hbs := m.Reg.Snapshot(time.Now())
	require.Len(t, hbs, 1)
	assert.WithinDuration(t, at, hbs[0].LastSeen, time.Second)
}
