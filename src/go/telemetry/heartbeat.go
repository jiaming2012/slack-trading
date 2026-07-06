package telemetry

import (
	"context"
	"os"
	"time"

	log "github.com/sirupsen/logrus"
)

// HeartbeatSourceServer is the heartbeats-table source value for the Go
// server's own liveness row.
const HeartbeatSourceServer = "go-server"

// HeartbeatStats contains aggregated playground statistics for the heartbeat.
type HeartbeatStats struct {
	LiveCount      int
	ReconcileCount int
	SimulatorCount int
	OpenOrderCount int
	LastTickTime   time.Time
}

// StatsProvider is a function that returns current heartbeat stats.
// Typically backed by DatabaseService.GetHeartbeatStats.
type StatsProvider func() HeartbeatStats

// EmitHeartbeatLog writes a structured log line with heartbeat stats.
func EmitHeartbeatLog(stats HeartbeatStats, startTime time.Time) {
	uptime := time.Since(startTime).Seconds()

	logFields := log.Fields{
		"event":                 "heartbeat",
		"live_playgrounds":      stats.LiveCount,
		"reconcile_playgrounds": stats.ReconcileCount,
		"simulator_playgrounds": stats.SimulatorCount,
		"open_orders":           stats.OpenOrderCount,
		"uptime_seconds":        int64(uptime),
	}

	if !stats.LastTickTime.IsZero() {
		logFields["last_tick_time"] = stats.LastTickTime.Format(time.RFC3339)
	}

	log.WithFields(logFields).Info("server heartbeat")
}

// emitHeartbeatMetrics records gauge metrics and the server's own
// last-seen heartbeat row.
func emitHeartbeatMetrics(ctx context.Context, reg *Registry, stats HeartbeatStats, startTime time.Time) {
	uptime := time.Since(startTime).Seconds()

	ActivePlaygrounds.Record(ctx, float64(stats.LiveCount), Attrs{"environment": "live"})
	ActivePlaygrounds.Record(ctx, float64(stats.ReconcileCount), Attrs{"environment": "reconcile"})
	ActivePlaygrounds.Record(ctx, float64(stats.SimulatorCount), Attrs{"environment": "simulator"})
	OpenOrders.Record(ctx, float64(stats.OpenOrderCount))

	hostname, _ := os.Hostname()
	UptimeSeconds.Record(ctx, uptime, Attrs{"host": hostname})

	if reg != nil {
		reg.RecordHeartbeat(HeartbeatSourceServer, "", "")
	}
}

// StartHeartbeat runs a background loop that records heartbeat gauges and
// structured logs every 30 seconds with live playground stats.
// It stops cleanly when the context is cancelled.
func StartHeartbeat(ctx context.Context, reg *Registry, getStats StatsProvider, startTime time.Time) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info("heartbeat: stopping")
			return
		case <-ticker.C:
			stats := getStats()
			emitHeartbeatMetrics(ctx, reg, stats, startTime)
			EmitHeartbeatLog(stats, startTime)
		}
	}
}
