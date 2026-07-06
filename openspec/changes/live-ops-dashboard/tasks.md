## 1. Toolchain

- [x] 1.1 Pin templ version; add `task gen:templ` and commit initial generated output for a hello-world `.templ` under `src/go/ops/views/`
- [x] 1.2 Add `task test:templ-diff` staleness guard (regenerate + `git diff --exit-code`, model-diff pattern)
- [x] 1.3 Add standalone Tailwind CLI + daisyUI; encode the handoff design tokens as the daisyUI theme; `task build:css`
- [x] 1.4 Vendor pinned `htmx.min.js`, htmx `sse.js` extension, `alpine.min.js`, `lightweight-charts.standalone.production.js`, IBM Plex Sans/Mono fonts under `src/go/ops/assets/`; serve everything via `go:embed`
- [x] 1.5 Add `task dev:ops` (templ watch + tailwind watch + `task app:dev`) and wire `gen:templ` + `build:css` into the Dockerfile before `go build`

## 2. Reader seam

- [x] 2.1 Define `TelemetryReader` interface + panel-shaped DTOs (fleet snapshot, order series, signal counts, candle stats, recent order events, infra status) in `src/go/ops/`
- [x] 2.2 Implement `fixtureReader` with deterministic data mirroring the design prototype's mocks (including per-window scaling)
- [x] 2.3 Wire reader selection in `cmd/main.go` (fixture until the telemetry store lands); mount `opsapi.SetupHandler(router.PathPrefix("/ops").Subrouter(), reader)`
- [x] 2.4 `telemetry.Pulse` deep module: `Subscribe(ctx) <-chan PulseEvent` with the flush-before-delivery invariant; registry write-hook classification (orders/heartbeats/signals/candles), debounced immediate flush single-flighted with the periodic flusher, fan-out with drop-don't-block; unit tests through `Subscribe` only (fake flusher + fake clock: coalescing, ordering, slow-subscriber)

## 3. Views and handlers

- [x] 3.1 Page shell: top bar, window selector (Alpine state scope: `selSymbols`, `selStrategies`, `sort`, `window`), infra strip, layout grids per handoff
- [x] 3.2 KPI row fragment (`/ops/fragments/kpis`) with strategy-health rollup coloring (worst-state rule)
- [x] 3.3 Fleet table fragment (`/ops/fragments/fleet`): health thresholds (60s/300s), status dots (CSS pulse/blink, reduced-motion respected), symbol chips, reject pills, row-click filter toggle, three sorts
- [x] 3.4 Filter chip block: symbol union + strategy intersection semantics server-side; clear control; `hx-push-url` state-in-URL
- [x] 3.5 Orders placed-vs-filled fragment: Lightweight Charts mount with JSON data island, handoff-token dark theme, and swap-aware mount hook (setData on data-only change, recreate on new fragment)
- [x] 3.6 Signals-by-type fragment: horizontal bar rows, per-type colors, window-scoped counts
- [x] 3.7 Candles-processed fragment: table with server-rendered SVG sparklines
- [x] 3.8 Recent-order-events fragment: event badges (placed/filled/rejected tints), side coloring
- [x] 3.9 SSE endpoint `GET /ops/events`: thin adapter over `Pulse.Subscribe` (named events per topic, heartbeat comments, client-disconnect cleanup); page wiring via htmx SSE extension — each panel re-fetches its fragment on its topic event with scope params via `hx-include`
- [x] 3.10 Degradation path: 60s keep-alive poll on the fleet table + "refreshed Ns ago" indicator; verify SSE reconnect after a server restart resumes updates without a manual reload

## 4. Tests and verification

- [x] 4.1 Handler tests over the fixture reader: full page, each fragment with scope params, deep-link state reproduction (`task test:ops`, no Postgres required)
- [x] 4.2 Unit tests for filter semantics (union/intersect), health classification boundaries (59/60/299/300s), and window scaling
- [ ] 4.3 Toolchain verification: clean build without templ/Node ✓, network-isolated asset check ✓ (go:embed, zero CDN refs) — Docker-image check pending: grodt-base-image-2 is not present on this Mac; verify `/ops` serves from the image at the next `task infra:deploy` (note: go.mod now requires go 1.25, the base image's Go 1.22.4 will auto-download the toolchain during build, needs network)
- [x] 4.4 Visual pass against the design handoff standalone build (side-by-side screenshot comparison); fix drift

## 5. Follow-up (unblocked 2026-07-06 — internal-telemetry-store landed)

- [x] 5.1 `postgresReader` against the real telemetry tables — READY: bind to the `src/go/telemetry` read functions (`FleetHeartbeats`, `WindowedTotals`, `SeriesBuckets`, `LatestGauges`); implement, swap wiring default, and re-run 4.1–4.4 against live data
