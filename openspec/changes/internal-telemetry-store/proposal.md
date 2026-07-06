## Why

ADR-0005 decided it: the otel-lgtm pipeline was oversized for two low-volume clients and — decisively — unverifiable (the operator could not tell whether the reporting pipeline itself worked). The decision is recorded but unimplemented: `src/go/telemetry` still holds OTel instruments, Python clients still ship OTel exporters, and no telemetry tables exist. This change builds the replacement, and it is the prerequisite for the `live-ops-dashboard` change, whose `postgresReader` is blocked on this store. Per operator direction, the module MUST be built so it can later be extracted into a separate server/database without reworking its callers.

## What Changes

- Rewrite `src/go/telemetry` as a self-contained module: synchronous recording API into an in-process registry, async flush to Postgres, and read-side query functions. Existing Go call sites keep recording through the same package with minimal signature churn.
- New Postgres storage in a dedicated `telemetry` schema inside the playground database: append-only metric points plus a last-seen heartbeat table, no foreign keys or joins to trading tables, 30-day retention prune. Schema isolation is the extraction seam — the schema can lift to a separate database wholesale.
- New HTTP ingest endpoint (`POST /telemetry/v1/metrics`, batch) on the existing REST server for out-of-process clients. Python strategies report heartbeats, signals, and datasource ticks through a small HTTP reporter replacing `engine/otel.py`.
- New alert evaluator: a server goroutine evaluating staleness and error-rate rules against the registry/store and posting to Slack directly. Error-rate feed comes from a logrus hook incrementing an error counter (per ADR-0005 — no log storage).
- **BREAKING (internal)**: all `go.opentelemetry.io/*` and Python `opentelemetry-*` dependencies removed; tracing (25+ span sites, W3C Go↔Python propagation) deleted, not ported; `utils/otel.go`, `utils/otel_logrus_bridge.go`, and OTel-specific tests retired.

## Capabilities

### New Capabilities

- `telemetry-recording`: the recording surface — Go synchronous instrument API (counters, gauges) and the HTTP ingest contract for external clients, including what happens when the store is unavailable (never block or crash trading).
- `telemetry-persistence`: the `telemetry` Postgres schema, flush/write path, retention prune, and read-side queries (the surface the live-ops-dashboard `TelemetryReader` binds to).
- `telemetry-alerting`: alert rules (strategy/datasource staleness, error rate), evaluation cadence, Slack delivery, and alert de-duplication.

### Modified Capabilities

<!-- none — no existing openspec capability covers telemetry; OTel removal is implementation cleanup recorded above -->

## Impact

- **Go**: `src/go/telemetry` rewritten (module-owned pgx access, no GORM, no `models` imports); `cmd/main.go` OTel SDK setup replaced with `telemetry.Init(pool)` + evaluator start; ~20 call-site files touched only where instrument signatures change; `utils/otel*.go` deleted.
- **Python**: `engine/otel.py` replaced by an HTTP reporter (stdlib/requests, buffered, fire-and-forget); OTel packages dropped from `grodt.yml` / `requirements.txt` (removes a numpy>=2.0 compatibility constraint-holder); OTel tests replaced with reporter tests.
- **Database**: new `telemetry` schema + migration; daily prune goroutine; no changes to trading tables.
- **Deploy**: otel-lgtm container on the Windows box decommissioned after cutover; `observability/` archived (per ADR-0005).
- **Downstream**: unblocks `live-ops-dashboard` task 5.1 (`postgresReader`).
- **Not covered**: external watcher-of-the-watcher (server death detection), log storage, distributed tracing, and the actual extraction into a separate server — this change only preserves that option.
