## 1. Module core (registry + store)

- [x] 1.1 Create `telemetry` schema migration (`metric_points`, `heartbeats`, indexes) applied at startup by the module (own pgx pool, plain SQL, no GORM/trading imports)
- [x] 1.2 Implement registry: typed counter/gauge instruments, label-keyed atomic accumulation, max-series guard metric
- [x] 1.3 Implement flusher: 10s delta flush to `metric_points`, heartbeat upserts, bounded retention + loud logging on failure, race-tested
- [x] 1.4 Implement read-side query functions (fleet heartbeat snapshot, windowed totals by label, bucketed series, recent gauges) shaped to the live-ops panel needs
- [x] 1.5 Implement daily prune (30 days, batched) recording its own outcome metric
- [x] 1.6 Testcontainers suite for schema, flush, upsert, windowed queries, prune; `task test:telemetry` target

## 2. Ingest + Python reporter

- [x] 2.1 `POST /telemetry/v1/metrics` handler (batch JSON, per-point validation and rejection reporting) mounted on the REST mux; feeds the registry
- [x] 2.2 Python `engine/telemetry_reporter.py`: buffered fire-and-forget HTTP reporter (drop-oldest on overflow, one log per outage window); unit tests with a fake server
- [x] 2.3 Migrate Python heartbeat/datasource-heartbeat/signal reporting to the reporter; delete `engine/otel.py`

## 3. Go call-site migration

- [x] 3.1 Re-back the existing `telemetry.*` instruments with the registry; migrate all Go call sites (orders, signals, candles, heartbeat stats) — grep-verified zero OTel instrument references
- [x] 3.2 Replace OTel SDK setup in `cmd/main.go` with `telemetry.Init(dsn)` + flusher/evaluator/prune goroutine startup
- [x] 3.3 Add logrus error-counter hook

## 4. Alerting

- [x] 4.1 Rule table (strategy staleness, datasource staleness, error rate) with thresholds; evaluator goroutine (30s) querying the store
- [x] 4.2 Slack delivery via existing webhook env; de-dup state machine (breach once, hourly re-notify, recovery notice); unit tests with fake clock
- [x] 4.3 End-to-end proof: kill a fixture strategy's heartbeats under `task test:smoke` conditions and observe the staleness alert path (fake Slack sink)

## 5. OTel removal + cutover

- [x] 5.1 Delete tracing: span sites, `models/trace_context.go` propagation, Twirp header plumbing, `utils/otel*.go`, OTel logrus bridge, and their tests (Python: `test_otel.py`, `test_trace_propagation.py`, `test_client_trace_id.py`, `test_trading_engine_otel.py`)
- [x] 5.2 Drop OTel deps from `go.mod`, `grodt.yml`, `requirements.txt`; full gate sweep (`go build ./...`, `task test`, `task test:python`, `task test:smoke`)
- [ ] 5.3 Operator-run: decommission otel-lgtm container on the Windows box; archive `observability/` (per ADR-0005); confirm Slack alerts arriving from the droplet
- [x] 5.4 Unblock and notify: flip `live-ops-dashboard` task 5.1 (`postgresReader`) from blocked to ready; resolve the shared heartbeat-identity open question in both designs
- [ ] 5.5 Re-pin run_strategy loop-lifecycle behaviors (heartbeat start/stop, signal-callback wiring) in a non-OTel test — that coverage rode along in the deleted test_trading_engine_otel.py
