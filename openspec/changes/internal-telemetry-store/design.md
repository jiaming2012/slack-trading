## Context

ADR-0005 (accepted, unimplemented) replaces the OTel pipeline with an in-process Telemetry module. Current state: `src/go/telemetry` defines OTel instruments (`OrdersPlaced`, `SignalsGenerated`, `ActivePlaygrounds`, …) recorded from ~20 Go call sites; Python clients (`engine/otel.py`, `engine/heartbeat.py`, `engine/datasource_heartbeat.py`) export via OTLP; alerting lives in retired Grafana rules. The operator has added a standing constraint: **the module may eventually move to a separate server/database — keep the boundary clean for that.** The `live-ops-dashboard` change consumes this store through its `TelemetryReader` seam.

## Goals / Non-Goals

**Goals:**
- Verifiable pipeline: a metric recorded is a row the operator can `SELECT` (or see fail loudly) — no opaque batch/export path.
- Trading is never impacted: recording is non-blocking; store outages degrade telemetry, not order flow.
- Extraction-ready boundary: every producer and consumer touches the module only through surfaces that survive a move to a separate process/database.
- Alerts answer "is the strategy actually running?" without any UI: staleness and error-rate to Slack.

**Non-Goals:**
- Distributed tracing (deleted per ADR-0005; a future need is a new decision).
- Log storage, dashboards (the dashboard is `live-ops-dashboard`), external watcher for server death, multi-tenant/auth on ingest (Tailscale-only posture).
- Actually running as a separate server — this change preserves the option, nothing more.

## Decisions

1. **Boundary = three narrow surfaces, all extraction-stable.**
   (a) *Recording*: Go callers use package-level typed instruments (`telemetry.OrdersPlaced.Inc(labels)`) backed by a `Recorder` interface. In-process today; if extracted, the same instruments are re-backed by an HTTP client — call sites never change.
   (b) *Ingest*: out-of-process producers (Python) use `POST /telemetry/v1/metrics` (batched JSON points). This is already the remote protocol — after extraction only the base URL changes, and the Go server itself becomes just another producer speaking it.
   (c) *Read*: consumers (dashboard `postgresReader`, status CLI) call the module's query functions; nothing outside the module touches `telemetry.*` tables. Alternative — letting the dashboard query tables directly — rejected: it welds the schema to a second owner and breaks extraction.

2. **Own schema, own connection, no ORM, no imports from trading code.** Tables live in a Postgres `telemetry` schema in the playground DB; the module owns a dedicated pgx pool and plain SQL; zero foreign keys or joins to trading tables; no `models`/`data` package imports. Extraction is then: point the pool at another DSN, `pg_dump` one schema. Alternative — GORM models beside the trading ones — rejected: reintroduces the coupling `close-gorm-db-leaks` just removed and drags trading migrations into telemetry's lifecycle.

3. **Registry + async flush.** Synchronous calls mutate an in-memory registry (atomic counters keyed by name+labels); a flusher goroutine writes deltas every 10s as append-only rows in `metric_points (name, labels jsonb, value, recorded_at)`; heartbeats additionally upsert `heartbeats (source, client_id, strategy, last_seen)` so "age of last heartbeat" is a point lookup, not a scan. Flush failure: log loudly, keep accumulating (bounded), retry next tick — recording never blocks and never errors to the caller. Alternative — synchronous per-record INSERTs — rejected: puts Postgres latency on the order path; the ADR's "synchronous" refers to the recording call, not the disk write.

4. **Ingest is the same registry.** The HTTP handler validates batch points and feeds the identical registry/flush path — one write pipeline, one place to verify. Malformed points are rejected per-point (207-style response), not per-batch, so one bad label never drops a heartbeat. Python reporter: stdlib HTTP, in-memory buffer, fire-and-forget with drop-on-overflow — a dead server must never wedge a strategy loop.

5. **Alerting evaluates the store, not the registry.** Evaluator goroutine ticks (30s): staleness rules (strategy heartbeat, datasource heartbeat vs thresholds) query `heartbeats`; error-rate rule reads the error counter fed by a logrus hook. Evaluating the *store* means an alert firing also proves the persistence path works — the verifiability property the OTel stack lacked. Rules are a Go table in v1 (typed, tested); YAML config deferred until a second consumer needs it. Alerts de-duplicate: fire once on breach, re-notify hourly while breached, notify recovery. Slack via the existing webhook env var.

6. **Retention**: daily prune goroutine deletes `metric_points` older than 30 days (`heartbeats` is bounded by construction). Simple `DELETE ... LIMIT` batches — telemetry volume (two clients) does not justify partitioning; revisit only if extraction changes the scale.

7. **Cutover order**: land module + schema → move Go call sites → move Python clients → delete OTel deps/tests → decommission otel-lgtm container. Each step leaves the system observable (old path removed only after the new one is proven by the smoke test).

## Risks / Trade-offs

- [Flush loses up to 10s of counts on hard crash] → Accepted: counters are operational, not accounting; heartbeat upserts are the freshest-critical data and share the same tick.
- [Registry memory growth from label cardinality] → Labels are closed sets (symbol, environment, client_id, signal_type); guard with a max-series warning metric so a bug is visible in the store itself.
- [Ingest endpoint unauthenticated] → Same Tailscale-only posture as every existing REST endpoint (kill-switch nit noted in HANDOFF applies platform-wide; fix together, not here).
- [Schema drift vs `live-ops-dashboard` expectations] → This change owns the schema; the dashboard's `postgresReader` adapts to it (already stated in that change's design). The read-query functions here are written against the dashboard's panel needs (fleet snapshot, windowed counts, series buckets) to keep one round of adaptation.
- [Deleting tracing removes cross-process debugging] → Recorded in ADR-0005; trace-context plumbing in `models/trace_context.go` and Twirp headers is removed with its tests.
- [Two DB pools (GORM + pgx) to one database] → Small, bounded cost; it is exactly what makes the database swappable later.

## Open Questions

- Does the Windows box's Metabase want read access to the `telemetry` schema for ad-hoc charts before the dashboard lands? Operator answered at sign-off (2026-07-06): stays unofficial — it can query the schema, but it is not a supported consumer.

## Resolved during implementation

- **Heartbeat identity** (was open here and in live-ops-dashboard): the heartbeats table key is `(source, client_id, strategy)` with `source` ∈ {`go-server`, `python-client`, `datasource:<name>`}; strategies are identified by `(client_id, strategy)` (e.g. `py-cc-01` · `OptionsStrategyBasic`). Operator confirmed at sign-off. The live-ops fleet table keys on the same pair.
- Heartbeat labels carried by the old Prometheus metric (`playground_id`, `state`, `symbol`) are not part of the heartbeats-table contract; they remain visible in structured logs only. If the dashboard needs them, extend the ingest heartbeat labels in that change.
