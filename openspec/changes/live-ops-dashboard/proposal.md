## Why

ADR-0005 replaced the OTel/Grafana stack with the in-process Telemetry module — metrics now live in the playground Postgres database, and Grafana is decommissioned. That leaves the operator with SQL as the only window into a running live simulation. The Grodt Live Ops design (Claude Design handoff, `design_handoff_live_ops/` in the design project) specifies the replacement: a single-screen fleet dashboard that answers "is anything broken?" and "what is each strategy doing right now?" at a glance. ADR-0006 fixes the stack: server-rendered templ + htmx + Alpine.js + Tailwind/daisyUI, served by the Go trading server.

## What Changes

- New frontend toolchain: `templ` code generation and standalone Tailwind CLI (daisyUI plugin) builds, both wrapped as Taskfile targets; htmx, Alpine.js, and TradingView Lightweight Charts (per amended ADR-0006) vendored as pinned static assets served by the Go server. No Node runtime.
- New `/ops` dashboard served by the existing REST server (Gorilla mux, port 8080): the Grodt Live Ops screen — infra strip (server uptime, datasource tick, ingest throughput), KPI row, strategies fleet table with status dots and heartbeat-age coloring, symbol/strategy filter chips, global time-window selector (15m/1h/4h/today), sort control, orders placed-vs-filled chart, signals-by-type breakdown, candles-processed and recent-order-events tables.
- Data-touching interactions are htmx fragment endpoints under `/ops/`; ephemeral UI state (selected filters, sort, window) lives in Alpine and travels as query parameters — no JSON API, no client-side data layer.
- Real-time updates over SSE (operator-directed, replacing fixed polling): interesting events (order placed/filled/rejected, ingest heartbeats) trigger an immediate telemetry flush, then a push that makes affected panels re-fetch — hidden behind the `telemetry.Pulse` deep module (one `Subscribe` surface, flush-before-delivery invariant, testable without HTTP or a database). A 60s keep-alive poll is the degradation path.
- Read-only query layer over the Telemetry Postgres store supplying the dashboard's rollups (heartbeat ages, order counts by state, signals by `signal_type` bucketed to the window, candles processed per symbol/period), behind a narrow reader interface.

> **Prerequisite / sequencing**: ADR-0005's internal Telemetry module (metrics → Postgres) is a recorded decision but **not yet implemented** — `src/go/telemetry` still uses the OTel SDK and no telemetry tables exist. The dashboard's query layer is designed against a `TelemetryReader` seam so UI work can proceed against a fixture implementation, but the dashboard cannot ship real data until the telemetry-store change lands. That change is drafted separately (it is not part of this proposal).

## Capabilities

### New Capabilities

- `frontend-toolchain`: the build/serve contract for server-rendered UI — templ generation, Tailwind/daisyUI CSS build, vendored pinned JS assets, Taskfile wrappers, and static-asset serving from the Go server.
- `live-ops-dashboard`: the operator-facing dashboard — layout, health/heartbeat semantics (<60s ok, 60–300s stale, ≥300s stalled), filter/window/sort behavior, and the telemetry read queries backing each panel.

### Modified Capabilities

<!-- none — the Telemetry module's write/alert requirements are untouched; this change only reads its store -->

## Impact

- **New code**: `src/go/ops/` (or similar) — templ components, htmx handlers, telemetry read queries; `assets/` for vendored htmx/Alpine and built CSS.
- **Server**: new routes mounted on the existing mux (port 8080); no Twirp/proto changes.
- **Toolchain**: `templ` and Tailwind-standalone binaries become build-time dependencies; new `task gen:templ`, `task build:css`, and dev-watch targets; Dockerfile gains the two build steps.
- **Database**: read-only queries against the telemetry tables (defined by the prerequisite telemetry-store change); no schema changes of its own.
- **Not covered**: auth (Tailscale-only exposure assumed, matching existing REST endpoints), mobile layout, and any write actions from the UI (kill-switch buttons etc. are a future change).
