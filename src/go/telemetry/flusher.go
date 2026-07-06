package telemetry

import (
	"context"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	// FlushInterval is how often accumulated registry data is written to the
	// store. Recording is synchronous into memory; this is the persistence
	// cadence (up to one interval of counter deltas can be lost on a hard
	// crash — accepted in the change design).
	FlushInterval = 10 * time.Second

	// PruneRetention is how long metric points are kept.
	PruneRetention = 30 * 24 * time.Hour

	// PruneBatchSize bounds each prune DELETE.
	PruneBatchSize = 5000

	// MetricPruneDeleted records each prune run's outcome.
	MetricPruneDeleted = "telemetry.prune.deleted_points"
)

// Flusher periodically drains the registry into the store. A failed flush
// logs loudly, restores counter deltas and heartbeats into the registry, and
// retries on the next tick — recording never blocks and never errors.
type Flusher struct {
	reg      *Registry
	store    *Store
	interval time.Duration
}

func NewFlusher(reg *Registry, store *Store) *Flusher {
	return &Flusher{reg: reg, store: store, interval: FlushInterval}
}

// Run flushes on every tick until ctx is cancelled, then performs one final
// flush so shutdown loses nothing.
func (f *Flusher) Run(ctx context.Context) {
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			f.FlushOnce(context.Background())
			log.Info("telemetry: flusher stopping")
			return
		case <-ticker.C:
			f.FlushOnce(ctx)
		}
	}
}

// FlushOnce drains and writes one snapshot. Returns false if the write
// failed (data was restored for retry).
func (f *Flusher) FlushOnce(ctx context.Context) bool {
	now := time.Now()
	points, hbs := f.reg.Snapshot(now)
	if len(points) == 0 && len(hbs) == 0 {
		return true
	}

	if err := f.store.InsertPoints(ctx, points); err != nil {
		log.Errorf("telemetry: FLUSH FAILED (points retained for retry): %v", err)
		f.reg.Restore(points, hbs)
		return false
	}
	if err := f.store.UpsertHeartbeats(ctx, hbs); err != nil {
		log.Errorf("telemetry: HEARTBEAT FLUSH FAILED (retained for retry): %v", err)
		f.reg.Restore(nil, hbs)
		return false
	}
	return true
}

// RunPrune deletes points older than PruneRetention once per day, recording
// the outcome as a metric.
func RunPrune(ctx context.Context, reg *Registry, store *Store) {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	prune := func() {
		cutoff := time.Now().Add(-PruneRetention)
		deleted, err := store.Prune(ctx, cutoff, PruneBatchSize)
		if err != nil {
			log.Errorf("telemetry: prune failed after %d deletions: %v", deleted, err)
		} else {
			log.Infof("telemetry: pruned %d metric points older than %s", deleted, cutoff.Format(time.RFC3339))
		}
		reg.AddCounter(MetricPruneDeleted, Attrs{}, float64(deleted))
	}

	prune()
	for {
		select {
		case <-ctx.Done():
			log.Info("telemetry: prune stopping")
			return
		case <-ticker.C:
			prune()
		}
	}
}
