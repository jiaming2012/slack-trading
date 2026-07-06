## ADDED Requirements

### Requirement: Synchronous, non-blocking Go recording API
The telemetry module SHALL expose typed instruments (counters and gauges) recorded by synchronous function calls into an in-process registry. A recording call SHALL NOT perform I/O, SHALL NOT return an error to the caller, and SHALL NOT block on store availability.

#### Scenario: Recording during store outage
- **WHEN** Postgres is unreachable and an order-placed counter is incremented
- **THEN** the call returns immediately, the increment is retained in the registry, and a loud error is logged by the flusher — order processing is unaffected

#### Scenario: Concurrent recording
- **WHEN** multiple goroutines increment the same counter with the same labels concurrently
- **THEN** no increments are lost and no data race is reported under `go test -race`

### Requirement: HTTP ingest for external producers
The server SHALL accept metric points from out-of-process clients via `POST /telemetry/v1/metrics` as a JSON batch. Accepted points SHALL feed the same registry and write pipeline as in-process recording. Invalid points SHALL be rejected individually without failing the rest of the batch, and the response SHALL identify which points were rejected and why.

#### Scenario: Batch with one malformed point
- **WHEN** a batch of 10 points contains one point with a missing metric name
- **THEN** 9 points are accepted into the registry and the response reports the single rejected point with its reason

#### Scenario: Ingest is protocol-stable under extraction
- **WHEN** a client is reconfigured with a different base URL for the telemetry service
- **THEN** the same request body and semantics apply with no client code changes

### Requirement: Python client reporter
Python strategy clients SHALL report strategy heartbeats, datasource heartbeats, and signal counts through a buffered HTTP reporter using the ingest endpoint. The reporter SHALL be fire-and-forget: send failures SHALL NOT raise into the strategy loop, and a full buffer SHALL drop oldest points rather than block.

#### Scenario: Server down during trading loop
- **WHEN** the ingest endpoint is unreachable while a strategy is running
- **THEN** the strategy's tick loop continues at full speed and the reporter logs the failure at most once per outage window

### Requirement: OTel removal
All `go.opentelemetry.io/*` imports and Python `opentelemetry-*` dependencies SHALL be removed, including tracing span sites, W3C trace-context propagation, and the OTel logrus bridge. Recording call sites SHALL migrate to the new instruments in the same change.

#### Scenario: Dependency sweep
- **WHEN** `go.mod`, `grodt.yml`, and `requirements.txt` are inspected after the change
- **THEN** no OpenTelemetry packages remain and `go build ./...` plus `task test:python` pass
