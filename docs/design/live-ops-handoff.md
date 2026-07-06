# Handoff: Grodt Live Ops — Strategy Observability Dashboard

> Copied verbatim from the Claude Design project (`design_handoff_live_ops/README.md`,
> project 27da3c2c-0fc6-4c20-aeb5-d5c93a2e76b1) as the implementation reference for the
> `live-ops-dashboard` OpenSpec change. The interactive prototype
> (`Grodt Live Ops (standalone).html`) lives in that design project.
> Deviations adopted by the OpenSpec change: refresh is SSE-push (not polling);
> strategy identity is (client_id, strategy) per the telemetry heartbeat contract.

## Overview
A single-screen, dark-themed operations dashboard for monitoring a fleet of algorithmic
trading strategies in real time. It answers, at a glance: *is anything broken?* and *what
is each strategy doing right now?* — with multi-select filtering (by symbol and by strategy)
and a global time-window selector that rescales every windowed metric.

## Fidelity
**High-fidelity.** Final colors, typography, spacing, and interactions are all specified
below. Recreate the UI closely, substituting the codebase's component primitives where
they exist.

## Layout (top → bottom)
Single scrolling page, max content width **1480px**, centered, `padding: 28px 32px 40px`.
Background `#0B0E15`. Vertical stack with `16px` gaps.

1. **Top bar** — wordmark `GRODT / LIVE OPS` + `LIVE` pill (left); clock + refresh + **Window
   selector** segmented control (right). Bottom border `1px solid #1C2434`.
2. **Infra strip** — one horizontal bar, three items with `1px` dividers: Go Server (uptime),
   Market Data · polygon (last tick), Ingest throughput (total candles/min). These are shared
   infrastructure, deliberately separate from per-strategy data.
3. **KPI row** — 4 equal cards (`grid-template-columns: repeat(4,1fr)`): Strategy health
   (`healthy / total`, colored by worst state), Orders filled · today, Orders rejected ·
   {window}, Signals generated · {window}.
4. **Strategies panel** — the core. Header (title + "showing X of Y" + sort segmented
   control), a filter block (Symbols row + Strategies row of toggle chips + Clear), then a
   dense table (one row per strategy).
5. **Main grid** (`2fr 1fr`) — Orders placed vs filled line chart (left); Rejected stat +
   Signals-by-type mini bar chart (right column, stacked).
6. **Mid grid** (`1fr 1fr`) — Candles processed table (left); Recent order events table (right).

All grids collapse to the filtered scope when any filter is active.

## Components

### Window selector (segmented control)
- Options: `15m`, `1h`, `4h`, `today`. Default `1h`.
- Container `.seg`: bg `#0D121C`, border `1px solid #1D2536`, radius `8px`, padding `3px`,
  `2px` gaps. Buttons `.segbtn`: transparent, color `#5C6880`, radius `6px`, `6px 12px`.
  Active `.segbtn.on`: bg `#1A2233`, color `#B9C2D4`.
- Changing it rescales: signal counts (bars + KPI + table column), rejected counts, and every
  "1h"-style label. Orders filled stays "today" (daily cumulative).

### KPI card (`.kpicard`)
- bg `#111623`, border `1px solid #1D2536`, radius `10px`, padding `18px 20px`.
- Caption `.metricname` (11px, `#5C6880`, mono) → value `.kpivalue` (30px, weight 600, mono,
  semantic color) → sub-line (12px, `#8B96AC`).
- Strategy-health value color: red if any strategy down, amber if any stale, else green.

### Strategies table (`.tbl.fleettbl`)
Columns, in order: status dot · **Strategy** (name + type) · **Client** · **Symbols** ·
**Heartbeat** (right) · **Candles/min** (right) · **Open** (right) · **Filled** (right, green) ·
**Signals** (right, blue) · **Rejects** (right).
- Header cells: 11px, uppercase, `letter-spacing .07em`, `#5C6880`, bottom border
  `1px solid #1D2536`.
- Body rows: `9px 10px` cells, bottom border `1px solid #161D2B`, `cursor: pointer`.
  Hover bg `#151d2e`. Selected row `.selrow` bg `oklch(0.75 0.11 245 / 0.1)`.
- Status dot 9×9 circle: `ok` green (pulsing), `warn` amber, `down` red (blinking).
- Heartbeat cell colored by age: ok `#B9C2D4`, warn amber, down red.
- Symbols shown as `.symchip` pills (bg `#1A2233`, color `#9BA7BD`, 11px mono).
- Rejects shown as `.rejpill`: zero = `#5C6880`; >0 = `.hot` (bg `oklch(0.7 0.19 25 / 0.16)`,
  red text).
- Clicking a row toggles that strategy into the strategy filter.

### Filter chips (`.fchip`)
- Two rows, each `74px` label ("Symbols" / "Strategies") + wrapping chips.
- Chip: bg `#0D121C`, border `1px solid #1D2536`, color `#8B96AC`, radius `999px`,
  `4px 10px`, 12px mono. Hover: border `#2A3550`, color `#B9C2D4`. Active `.on`: bg
  `oklch(0.75 0.11 245 / 0.14)`, border `oklch(0.75 0.11 245 / 0.5)`, color
  `oklch(0.8 0.11 245)`.
- A `× clear` button (`.clearbtn`) appears only when a filter is active.

### Sort segmented control
Same `.seg`/`.segbtn` styling. Options: `heartbeat` (default — sick strategies float to top,
sorted by descending heartbeat age), `name`, `activity` (filled + open, descending).

### Orders placed vs filled (line chart)
- Implemented with TradingView Lightweight Charts per amended ADR-0006 (the handoff's
  original SVG spec is superseded): two step/line series, placed `oklch(0.78 0.11 245)`
  (blue), filled `oklch(0.82 0.17 155)` (green). Legend + x-axis 09:30 → now.

### Signals by signal_type (mini bar chart)
- One horizontal bar per signal type present in scope. Row = label (`108px`, mono, `#9BA7BD`)
  + track (`flex:1`, height 10px, bg `#0D121C`, radius 5px) + fill (width = count/max, colored
  by type) + count (right, mono, weight 600).
- Type colors: covered_call `oklch(0.82 0.17 155)`, mean_reversion `oklch(0.75 0.11 245)`,
  momentum `oklch(0.72 0.13 200)`, pairs_trade `oklch(0.83 0.14 80)`.
- Bar counts respect the active filters and the selected window.

### Candles processed table
Columns: Symbol · Period · sparkline (SVG polyline, `oklch(0.72 0.13 200)`) · /min · Total.

### Recent order events table
Columns: Time · Event badge · Instrument · Side · Qty · Price · Client.
Event badges (`.ev`): filled = green tint, placed = blue tint, rejected = red tint.
Side colored: buy/sell_to_open green (`.sideup`), sell/close red (`.sidedown`).

## Interactions & Behavior
- **Symbol filter** — multi-select; multiple picks **union** (show strategies trading ANY
  selected symbol).
- **Strategy filter** — multi-select; clicking a table row toggles membership too.
- **Symbol × Strategy** — the two dimensions **intersect** (a strategy must pass both).
- Selecting a filter updates: "showing X of Y" count, all 4 KPIs, the placed/filled chart,
  rejected/signals panels, candles table, and order-events feed — all scope to the filtered
  set.
- **Window** — global; rescales signal counts (bars + KPI + Signals table column), rejected
  counts, and all windowed labels.
- **Sort** — reorders the visible table rows only.
- Status dots animate: healthy pulse (2.4s), down blink (1s). Respect
  `prefers-reduced-motion`.

## State Management
Four pieces of UI state: `selSymbols: string[]`, `selStrategies: string[]`,
`sort: 'hb' | 'name' | 'flow'` (default `'hb'`), `window: '15m' | '1h' | '4h' | 'today'`
(default `'1h'`). Everything else is **derived** from these + the source data on each
render. No other persisted state.

## Design Tokens
**Colors**
- Background `#0B0E15`; panels `#111623`; inner tracks `#0D121C`.
- Borders `#1D2536` / `#1C2434` / `#1A2233`; row dividers `#161D2B` / `#1A2130`.
- Text: primary `#E8ECF4`, headings `#B9C2D4` / `#D6DDEA`, muted `#8B96AC`, dim `#5C6880`.
- Semantic: green `oklch(0.82 0.17 155)`, amber `oklch(0.83 0.14 80)`, red
  `oklch(0.7 0.19 25)`, blue `oklch(0.75 0.11 245)`, teal `oklch(0.72 0.13 200)`.

**Typography**
- Sans: `IBM Plex Sans` (400/500/600/700) — labels, headings.
- Mono: `IBM Plex Mono` (400/500/600) — all numbers, ids, tickers, metric names.
- Sizes: KPI value 30px; big stat 40px; panel title 13px uppercase `.06em`; table 13px;
  captions 11–12px.

**Radius**: cards/panels 10px; chips/pills 5px & 999px; segmented control 8px, buttons 6px.

**Spacing**: page padding 28/32px; card padding 18–20px; grid gaps 16px.

## Heartbeat thresholds (health logic)
- `< 60s` → **ok** (green).
- `60s–300s` → **stale** (amber).
- `≥ 300s` → **stalled** (red).
Used for the dot, the heartbeat cell color, and the Strategy-health KPI rollup.

## Assets
No image assets. Icons are simple CSS shapes (dots). Fonts self-hosted (IBM Plex Sans +
Mono, already vendored under `src/go/ops/assets/fonts/`).
