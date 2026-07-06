## Context

ADR-0005 retires the OTel→Grafana pipeline in favor of an in-process Telemetry module persisting metrics to the playground Postgres database. ADR-0006 fixes the frontend stack for the operator UI: server-rendered templ + htmx + Alpine.js + Tailwind/daisyUI, served by the Go trading server. The UI to build is fully specified by the Claude Design handoff (`design_handoff_live_ops/README.md` + interactive standalone build): a single-screen fleet dashboard with an infra strip, KPI row, strategies table, symbol/strategy filters, a global time-window selector, and four data panels. Design tokens, health thresholds, and interaction semantics are all pinned there.

**Current state**: `src/go/telemetry` still holds OTel instruments; the Postgres telemetry store does not exist yet. The REST server (Gorilla mux, port 8080, `cmd/main.go`) mounts subrouters per API domain (`/trades`, `/accounts`, `/kill-switch`, …) — the dashboard follows that pattern.

## Goals / Non-Goals

**Goals:**
- The Live Ops screen served at `/ops` by the existing REST server, matching the handoff's layout, tokens, and interaction contract.
- A frontend toolchain that keeps the repo Node-free: templ codegen + Tailwind standalone CLI, Taskfile-wrapped, Dockerfile-integrated.
- A `TelemetryReader` interface as the single seam between the dashboard and the (future) telemetry store, with a fixture implementation for development and tests.

**Non-Goals:**
- Implementing the ADR-0005 telemetry store itself (separate change; this change consumes its tables through the reader seam).
- Auth on `/ops` (deployment is Tailscale-only, same posture as existing REST endpoints — revisit if exposure changes).
- Mobile/responsive layout, write actions from the UI (halting, order actions), historical analysis views.

## Decisions

1. **One package: `src/go/ops`** — templ components (`src/go/ops/views/`), htmx fragment handlers, and the `TelemetryReader` interface + Postgres/fixture implementations. Mounted from `cmd/main.go` as `opsapi.SetupHandler(router.PathPrefix("/ops").Subrouter(), reader)`, mirroring the existing `*api.SetupHandler` convention. Alternative — splitting views into a top-level `web/` tree — rejected: the codebase organizes by domain package, not by layer.

2. **Full page + fragment endpoints.** `GET /ops` renders the whole page; each panel that reacts to filter/window/sort state is a fragment endpoint (`GET /ops/fragments/fleet`, `/kpis`, `/orders-chart`, `/signals`, `/candles`, `/events`) taking `symbols`, `strategies`, `window`, `sort` query params. htmx triggers: any filter/window/sort change fires one request per affected panel via `hx-include` on a shared form; a 5s `hx-trigger="every 5s"` poll refreshes the fleet table and KPIs. Alternative — SSE/WebSocket push — rejected for v1: polling at 5s matches the handoff's "refreshed Ns ago" affordance and needs no new infrastructure.

3. **State split per ADR-0006.** `selSymbols`, `selStrategies`, `sort`, `window` live in one Alpine `x-data` scope; chips/segmented controls mutate it instantly (visual toggle) and htmx sends it as query params. The server is stateless per request and recomputes scoped rollups. Deep-linking falls out for free: state serializes to the URL via `hx-push-url`.

4. **Time-series charts use TradingView Lightweight Charts (ADR-0006 amendment); sparklines stay server-rendered SVG.** The placed-vs-filled panel mounts a Lightweight Charts instance (two step/line series, dark theme mapped from the handoff tokens) — the library earns its ~45 KB with crosshair, hover values, and time-axis handling that static SVG can't offer in a trading UI. Chart data stays hypermedia-shaped: the htmx fragment carries the series as a `<script type="application/json">` data island plus a mount hook; swapping the fragment re-renders the chart from the new island — no chart-specific JSON endpoints. The candles-table sparklines and the signals horizontal bars remain templ-rendered SVG/HTML — a chart instance per table row is not worth the weight. Alternative — the library fetching its own data — rejected: it would create a parallel JSON API and split scope handling across two request paths.

5. **`TelemetryReader` seam.** Interface with methods shaped by the panels, not by tables: `FleetSnapshot(ctx, scope)`, `OrderSeries(ctx, scope, window)`, `SignalCounts(ctx, scope, window)`, `CandleStats(ctx, scope)`, `RecentOrderEvents(ctx, scope, n)`, `InfraStatus(ctx)`. Two implementations: `postgresReader` (real, blocked on the telemetry-store change) and `fixtureReader` (deterministic data mirroring the design prototype's mocks — used in dev mode and view tests). Selection by constructor wiring in `cmd/main.go`, not env sniffing inside the package.

6. **Styling pipeline.** daisyUI theme encodes the handoff's tokens (bg `#0B0E15`, panel `#111623`, semantic oklch colors, IBM Plex Sans/Mono); Tailwind standalone CLI scans `.templ` sources; output CSS + vendored `htmx.min.js` / `alpine.min.js` / `lightweight-charts.standalone.production.js` (pinned versions, checked into `src/go/ops/assets/`) served via `go:embed` — the binary stays self-contained for the Docker deploy. Fonts self-hosted in the same embed (no Google Fonts at runtime; the droplet should not depend on third-party CDNs).

7. **Taskfile targets** (per the repo convention that every entry point gets a wrapper): `gen:templ`, `build:css`, `dev:ops` (templ watch + tailwind watch + server), and `test:ops`. `task build` / Dockerfile run `gen:templ` + `build:css` before `go build`.

## Risks / Trade-offs

- [Telemetry store not yet implemented] → The reader seam isolates the dependency; the dashboard ships behind the fixture until the store change lands, and the `postgresReader` task is explicitly blocked on it in tasks.md. Risk of schema drift between the two changes → the telemetry-store change owns the schema; `postgresReader` adapts to it, never the reverse.
- [Generated `*_templ.go` files in the repo vs generated at build] → Commit them (like the protobuf stubs) so `go build ./...` works without the templ binary; `gen:templ` + a CI-style diff check (same pattern as `test:model-diff`) guards staleness.
- [Polling load: 6 fragment endpoints × 5s] → Only fleet+KPIs poll; other panels refresh on interaction. All queries are indexed aggregates over recent windows; if cost shows up, add a single combined snapshot endpoint.
- [templ is a new codegen dependency] → Pinned version in Taskfile like protoc/twirp; small blast radius (one package imports it).
- [Chart re-mount on every fragment swap (poll or filter change) could flicker] → Mount hook diffs the data island and calls `series.setData` on the existing instance when only data changed, recreating the chart only when the fragment is genuinely new. Status-dot animations are pure CSS.

## Open Questions

- ~~Strategy identity~~ RESOLVED by `internal-telemetry-store` (see its design §Resolved): fleet rows key on `(client_id, strategy)` from the `telemetry.heartbeats` table (`source` ∈ go-server / python-client / datasource:<name>). Note: `playground_id`/`state`/`symbol` are NOT in the heartbeat contract — if a fleet-table column needs them, extend the ingest heartbeat labels in this change.
- Whether `/ops` should also surface kill-switch state (read-only banner) in v1 — trivially available from `haltController`, but the handoff doesn't show it. Default: no (scope discipline); flag for the operator at sign-off.
