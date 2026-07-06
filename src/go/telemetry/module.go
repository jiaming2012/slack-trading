package telemetry

import (
	"context"
	"fmt"
)

// Module is the assembled telemetry system: registry (recording), store
// (persistence + reads), and background flush/prune. It is the single
// extraction seam — if telemetry moves to its own server, Init is re-backed
// by an HTTP client and everything above this surface stays put.
type Module struct {
	Reg     *Registry
	Store   *Store
	Pulse   *Pulse
	flusher *Flusher
}

// Init connects the store, applies the schema migration, and binds the
// package-level instruments. It does NOT start background work — call
// Start(). On error the instruments stay nil and every call site's nil-check
// makes recording a no-op: telemetry failure never blocks trading.
func Init(ctx context.Context, dsn string) (*Module, error) {
	store, err := NewStore(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("telemetry init: %w", err)
	}
	reg := NewRegistry()
	Bind(reg)
	flusher := NewFlusher(reg, store)
	pulse := NewPulse(flusher)
	reg.SetWriteHook(pulse.Observe)
	return &Module{Reg: reg, Store: store, Pulse: pulse, flusher: flusher}, nil
}

// Start launches the flush, prune, and pulse loops. They stop when ctx is
// cancelled.
func (m *Module) Start(ctx context.Context) {
	go m.flusher.Run(ctx)
	go RunPrune(ctx, m.Reg, m.Store)
	go m.Pulse.Run(ctx)
}

// Close releases the store's connection pool.
func (m *Module) Close() {
	m.Store.Close()
}
