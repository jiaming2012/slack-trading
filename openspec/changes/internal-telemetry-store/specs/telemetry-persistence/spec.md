## ADDED Requirements

### Requirement: Isolated telemetry schema
Telemetry data SHALL live in a dedicated `telemetry` Postgres schema containing an append-only `metric_points` table and a last-seen `heartbeats` table. The schema SHALL have no foreign keys to, and no queries joining, tables outside the schema, and the module SHALL access it through its own connection pool without GORM or imports from trading packages.

#### Scenario: Schema is independently movable
- **WHEN** the `telemetry` schema is dumped and restored into a different database and the module's DSN is repointed
- **THEN** the module operates unchanged and no trading-table reference breaks

### Requirement: Periodic flush with verifiable persistence
The registry SHALL flush accumulated deltas to `metric_points` on a fixed interval (10s), and heartbeat-class metrics SHALL additionally upsert `heartbeats(source, client_id, strategy, last_seen)`. A flush failure SHALL be logged loudly, retain data bounded in memory, and retry on the next tick.

#### Scenario: Metric visible via SQL
- **WHEN** an order is filled and one flush interval elapses
- **THEN** a `SELECT` on `telemetry.metric_points` returns the increment with its labels and timestamp

#### Scenario: Heartbeat age is a point lookup
- **WHEN** the read side asks for a strategy's heartbeat age
- **THEN** it is answered from the `heartbeats` row for that (client_id, strategy) without scanning `metric_points`

### Requirement: Read-side query surface
The module SHALL expose read functions covering the live-ops dashboard's panel needs — fleet heartbeat snapshot, windowed counter totals (by label, for windows 15m/1h/4h/today), time-bucketed series, and recent gauge values. External consumers SHALL use these functions; direct SQL against `telemetry.*` from other packages is out of contract.

#### Scenario: Windowed signal counts
- **WHEN** signal counts are requested for window `15m` grouped by `signal_type`
- **THEN** totals cover exactly the trailing 15 minutes and group per label value

### Requirement: Retention prune
A daily prune SHALL delete `metric_points` rows older than 30 days in bounded batches. The prune SHALL record its own outcome as a telemetry metric.

#### Scenario: Old points removed
- **WHEN** the prune runs with rows older than 30 days present
- **THEN** those rows are deleted, newer rows remain, and a prune-outcome metric is recorded
