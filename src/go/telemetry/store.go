package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store owns all access to the telemetry schema. It holds its own pgx pool —
// no GORM, no imports from trading packages, no foreign keys to trading
// tables — so the schema (and this module) can move to a separate database
// without touching anything else.
type Store struct {
	pool *pgxpool.Pool
}

// migration is idempotent DDL applied at startup.
const migration = `
CREATE SCHEMA IF NOT EXISTS telemetry;

CREATE TABLE IF NOT EXISTS telemetry.metric_points (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL,
    labels      JSONB NOT NULL DEFAULT '{}'::jsonb,
    value       DOUBLE PRECISION NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS metric_points_name_recorded_at_idx
    ON telemetry.metric_points (name, recorded_at DESC);

CREATE TABLE IF NOT EXISTS telemetry.heartbeats (
    source    TEXT NOT NULL,
    client_id TEXT NOT NULL DEFAULT '',
    strategy  TEXT NOT NULL DEFAULT '',
    last_seen TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (source, client_id, strategy)
);
`

// NewStore connects a dedicated pool to dsn and applies the telemetry schema
// migration.
func NewStore(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("telemetry: parse dsn: %w", err)
	}
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("telemetry: connect: %w", err)
	}
	if _, err := pool.Exec(ctx, migration); err != nil {
		pool.Close()
		return nil, fmt.Errorf("telemetry: migrate: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

// InsertPoints writes flushed points in one batch.
func (s *Store) InsertPoints(ctx context.Context, points []Point) error {
	if len(points) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, p := range points {
		labels, err := json.Marshal(p.Attrs)
		if err != nil {
			return fmt.Errorf("telemetry: marshal labels for %s: %w", p.Name, err)
		}
		batch.Queue(
			`INSERT INTO telemetry.metric_points (name, kind, labels, value, recorded_at) VALUES ($1, $2, $3, $4, $5)`,
			p.Name, p.Kind, labels, p.Value, p.RecordedAt,
		)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range points {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("telemetry: insert points: %w", err)
		}
	}
	return nil
}

// UpsertHeartbeats writes last-seen rows; later timestamps win.
func (s *Store) UpsertHeartbeats(ctx context.Context, rows []HeartbeatRow) error {
	if len(rows) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, hb := range rows {
		batch.Queue(
			`INSERT INTO telemetry.heartbeats (source, client_id, strategy, last_seen)
             VALUES ($1, $2, $3, $4)
             ON CONFLICT (source, client_id, strategy)
             DO UPDATE SET last_seen = GREATEST(telemetry.heartbeats.last_seen, EXCLUDED.last_seen)`,
			hb.Source, hb.ClientID, hb.Strategy, hb.LastSeen,
		)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range rows {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("telemetry: upsert heartbeats: %w", err)
		}
	}
	return nil
}

// Prune deletes metric points older than cutoff in bounded batches and
// returns the number of rows deleted.
func (s *Store) Prune(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx,
			`DELETE FROM telemetry.metric_points
             WHERE id IN (
                 SELECT id FROM telemetry.metric_points
                 WHERE recorded_at < $1
                 ORDER BY id
                 LIMIT $2
             )`,
			cutoff, batchSize,
		)
		if err != nil {
			return total, fmt.Errorf("telemetry: prune: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < int64(batchSize) {
			return total, nil
		}
	}
}
