# Server-rendered hypermedia frontend: templ + htmx + Alpine.js + Tailwind/daisyUI

With Grafana decommissioned (ADR-0005) and telemetry now SQL-queryable in the playground Postgres database, the operator UI (starting with the Grodt Live Ops dashboard) must be built and served by the trading server itself. We choose a server-rendered hypermedia stack over a JavaScript SPA: **templ** for type-safe, compiled HTML components in Go; **htmx** for server-driven partial updates (polling refreshes, filtered re-renders); **Alpine.js** for the small amount of purely client-side state (filter chips, window selector, sort); **Tailwind CSS + daisyUI** for styling. The Go server renders every view; there is no client-side data layer, no JSON API for the UI beyond what htmx endpoints return as HTML fragments, and no Node runtime in production.

## Considered options

- **React/Vue/Svelte SPA** (the default the design handoff assumes). Rejected: it introduces a second application — Node toolchain, bundler, client-side router, and a JSON API surface duplicating queries the server can render directly. For a single-operator internal dashboard the SPA's payoff (rich offline client state) never materializes, while its costs (dependency churn, build complexity, a frontend/backend contract to keep in sync) are permanent.
- **Grafana**. Already rejected by ADR-0005 (unverifiable pipeline, decommissioned); additionally, the Live Ops design's fleet interactions (symbol×strategy filter intersection, click-row-to-filter) exceed what Grafana panels express.
- **Plain `html/template`**. Rejected in favor of templ: templ components are Go functions checked at compile time, composable per-panel (which is exactly the unit htmx swaps), and eliminate the runtime template-parsing failure mode.

## Consequences

- Interactivity is split by kind: anything touching data is an htmx request returning a rendered fragment (server recomputes scoped rollups per request); anything ephemeral and instant (toggling a chip, switching sort/window before the fetch) is Alpine state. The Live Ops handoff's four pieces of UI state (`selSymbols`, `selStrategies`, `sort`, `window`) live in the DOM/Alpine and travel to the server as query parameters — no state store on either side.
- Two build steps join the toolchain, both Taskfile-wrapped like `gen:proto`: `templ generate` (Go code-gen; generated `*_templ.go` files) and the standalone Tailwind CLI (CSS build with daisyUI plugin; no Node needed — the design handoff's tokens become the daisyUI theme).
- htmx and Alpine.js are vendored as pinned static assets served by the Go server — no CDN dependency, works on the Tailscale-only deployment.
- The frontend inherits the server's deploy unit: dashboard changes ship by redeploying grodt. Acceptable for one operator; it would be the first thing to revisit if the UI ever gains users who aren't also operating the server.
