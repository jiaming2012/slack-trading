## ADDED Requirements

### Requirement: Live Ops page
The server SHALL serve the Grodt Live Ops dashboard at `GET /ops` on the existing REST port, rendering (top to bottom): top bar with window selector, infra strip (server uptime, datasource last tick, ingest throughput), KPI row (strategy health rollup, orders filled today, orders rejected in window, signals in window), strategies fleet table with filter chips and sort control, orders placed-vs-filled chart, signals-by-type breakdown, candles-processed table, and recent-order-events table — per the design handoff's layout and design tokens.

#### Scenario: Full page render
- **WHEN** an operator requests `GET /ops` with no query parameters
- **THEN** the full page renders with default state (no filters, window `1h`, sort `heartbeat`) and all panels populated from the telemetry reader

### Requirement: Fleet health semantics
Each strategy row SHALL derive health from heartbeat age: below 60s is healthy, 60s to below 300s is stale, 300s and above is stalled. The status dot, heartbeat cell color, and the strategy-health KPI rollup SHALL all use this classification, and the KPI value SHALL color by the worst state present (any stalled → red, else any stale → amber, else green).

#### Scenario: Stale strategy surfaces in rollup
- **WHEN** one strategy's last heartbeat is 90 seconds old and all others are under 60 seconds
- **THEN** its row shows an amber dot and amber heartbeat cell, and the strategy-health KPI shows amber with a reduced healthy count

#### Scenario: Stalled strategy floats to top under default sort
- **WHEN** sort is `heartbeat` and a strategy's heartbeat age is 300 seconds or more
- **THEN** that strategy appears first in the table with a red blinking dot

### Requirement: Symbol and strategy filtering
Symbol chips SHALL multi-select as a union (strategies trading ANY selected symbol match); strategy selection SHALL multi-select; the two dimensions SHALL intersect. Clicking a fleet-table row SHALL toggle that strategy's membership in the strategy filter. An active filter SHALL scope every panel (KPIs, charts, breakdowns, tables) and show a clear control.

#### Scenario: Union within symbols, intersection across dimensions
- **WHEN** symbols AAPL and COIN are selected and one strategy is selected which trades only COIN
- **THEN** only that strategy is shown, and all panels reflect only its activity

#### Scenario: Clearing filters
- **WHEN** the clear control is activated
- **THEN** all panels return to the unfiltered fleet scope and the clear control disappears

### Requirement: Global time window
A segmented control SHALL offer windows `15m`, `1h`, `4h`, `today` (default `1h`). Changing it SHALL rescale every windowed metric (rejected counts, signal counts in KPIs, breakdown bars, and table columns) and update their labels. Orders-filled-today SHALL remain a daily cumulative regardless of window.

#### Scenario: Window change rescales signals
- **WHEN** the window changes from `1h` to `15m`
- **THEN** signal and rejection counts re-query for the 15-minute bucket and their panel labels read `· 15m`, while orders filled still reads `· today`

### Requirement: Fragment endpoints and push-driven refresh
Panels SHALL update via htmx fragment endpoints under `/ops/fragments/*` that accept `symbols`, `strategies`, `window`, and `sort` query parameters and return rendered HTML fragments. Panel refresh SHALL be push-driven: the page holds one SSE connection to `/ops/events` and each panel re-fetches its fragment when an event for its topic arrives. A slow keep-alive poll (60 seconds) SHALL bound staleness when the SSE connection is down. UI state SHALL be reflected in the URL so a reloaded or shared URL reproduces the same view.

#### Scenario: Fragment request with scope
- **WHEN** `GET /ops/fragments/fleet?symbols=AAPL&window=4h&sort=activity` is requested
- **THEN** the response is an HTML fragment of the fleet table scoped to AAPL, 4-hour window, activity sort — with no full-page chrome

#### Scenario: Chart fragment carries its data
- **WHEN** the orders-chart fragment is requested with any scope
- **THEN** the fragment contains the series as an embedded JSON data island and the Lightweight Charts instance renders from it, with no separate data request issued by the chart

#### Scenario: Deep link reproduces state
- **WHEN** an operator reloads `/ops?symbols=AAPL&strategies=py-cc-01&window=4h`
- **THEN** the page renders with those filters and window already applied

### Requirement: Pulse — flush-then-push event seam
A `telemetry.Pulse` module SHALL expose exactly one subscription surface (`Subscribe` returning a channel of topic events: fleet, orders, signals, candles) and SHALL guarantee that an event is delivered only after the flush that persisted its triggering data has committed. Interesting registry writes (order placed/filled/rejected, ingest heartbeats, signals, candles) SHALL trigger an immediate coalesced flush followed by the push; recording call sites SHALL NOT change. Slow subscribers SHALL have events dropped rather than ever blocking recording or flushing. The SSE endpoint SHALL be a thin adapter over `Subscribe`.

#### Scenario: Fill visible on arrival
- **WHEN** an order fill is recorded
- **THEN** within the coalescing window a flush commits and a single `orders` (and `fleet`) event is delivered, and a fragment fetched in response returns data that includes the fill

#### Scenario: Burst coalesces
- **WHEN** ten fills are recorded within one debounce window
- **THEN** exactly one immediate flush occurs and at most one event per affected topic is delivered

#### Scenario: Testable through the seam
- **WHEN** the Pulse unit tests run
- **THEN** they drive registry writes and assert coalescing, ordering (flush before delivery), and drop-don't-block behavior entirely through `Subscribe` with fake flusher and clock — no HTTP server and no database

#### Scenario: Slow subscriber cannot stall trading
- **WHEN** a subscriber stops draining its channel while orders keep recording
- **THEN** recording and flushing proceed unblocked and that subscriber misses events instead of applying back-pressure

### Requirement: Telemetry reader seam
All dashboard data access SHALL go through a `TelemetryReader` interface shaped by the panels (fleet snapshot, order series, signal counts, candle stats, recent order events, infra status). A deterministic fixture implementation SHALL exist for development and view tests; the Postgres implementation SHALL be the only component that knows the telemetry store schema.

#### Scenario: Dashboard runs on fixture data
- **WHEN** the server is wired with the fixture reader (telemetry store absent)
- **THEN** `/ops` renders fully with deterministic fixture data and no database queries

#### Scenario: View tests are store-independent
- **WHEN** `task test:ops` runs on a machine with no Postgres available
- **THEN** all view and handler tests pass using the fixture reader
