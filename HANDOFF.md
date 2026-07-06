# Session Handoff — Telemetry Cutover + Live Ops Dashboard

**As of:** 2026-07-06 · **Branch:** `dev`, **13 commits ahead of origin (unpushed — operator decision)**

## Executive summary

Two OpenSpec changes were signed off and implemented today, completing the observability replatform that ADR-0005/0006 decided:

1. **`internal-telemetry-store`** (18/20 tasks) — ADR-0005 executed. OpenTelemetry is GONE (Go + Python + deps, −1,497 lines); metrics now flow through an in-process registry into a dedicated `telemetry` Postgres schema (own pgx pool, no GORM, no FKs — extraction-ready per operator constraint). Python clients report over plain HTTP (`POST /telemetry/v1/metrics`, fire-and-forget). Alerting: a 30s evaluator reads the *store* (a broken flush pipeline surfaces as staleness alerts, never silence) and posts to Slack with de-dup (fire once / hourly re-notify / recovery notice).
2. **`live-ops-dashboard`** (19/20 tasks) — the `/ops` operator screen on the ADR-0006 stack (templ + htmx + Alpine + Tailwind/daisyUI + Lightweight Charts; zero Node, zero CDN, assets `go:embed`ded). Fleet table with health dots (60s/300s thresholds), symbol∪ × strategy∩ filters, window selector, sorts, deep links. Real-time via SSE: interesting events trigger an immediate coalesced flush THEN the push (`telemetry.Pulse` deep module — single `Subscribe` surface, flush-before-delivery invariant, drop-don't-block). **Measured ingest→SSE-frame latency: ~1.2s.** Verified live end-to-end: a POSTed heartbeat renders as a fleet row on `/ops` from the real store.

Full gate sweep green at cutover: `go build ./...` · `task test` · `lint:package-names` · `test:no-gorm-leaks` · `test:telemetry` · `test:ops` · `test:python` (412/0) · `test:smoke` (real AAPL fill on the new stack). Both changes `openspec validate` clean; roadmap cards yellow.

Also today: ADR-0006 recorded + amended (Lightweight Charts); design handoff imported to `docs/design/live-ops-handoff.md`; frontend stack documented on Notion ("Frontend Stack (reusable)" under G.R.O.D.T.).

## Operator actions needed (priority order)

1. **ROTATE the Google service-account key** — carried from 2026-07-05, still open: `credentials.json` in git history; `vultr_ml_id_rsa` + `my-new-sealedsecrets.pem` untracked in repo root.
2. **Push decision** — 13 commits on `dev` (list in `git log origin/dev..dev`).
3. **Telemetry cutover (task 5.3 of internal-telemetry-store)**: decommission the otel-lgtm container on the Windows box (reclaims RAM), archive `observability/`, confirm Slack staleness/error alerts arrive from the droplet after deploy. NOTE the deploy is **breaking** for telemetry: OTLP env vars are dead; Python strategies need the new code to report.
4. **Next `task infra:deploy`**: verify `/ops` serves from the Docker image (task 4.3 remainder — `grodt-base-image-2` isn't on this Mac so it couldn't be checked locally). `go.mod` now requires **go 1.25**; the base image's Go 1.22.4 will auto-download the toolchain during build (needs network) — or bump the base image.
5. **ADR-0004 decision** (EventStoreDB role) — still drafted/pending, carried.
6. **Validate covered-call regression pins** (`task test:demo-covered-call`) when Polygon quota allows — carried; not re-validated since the refactor series.
7. `migrate-live-account-type-data` — carried, never autonomous.

## Small code follow-ups (not blocking)

- `internal-telemetry-store` 5.5: re-pin run_strategy loop-lifecycle tests (heartbeat start/stop, signal-callback wiring) — that coverage rode along in the deleted `test_trading_engine_otel.py`.
- Fleet **Open** column shows 0 in postgres mode: per-strategy open-order counts need a `client_id` label on the open-orders gauge.
- Candle **Period** column is hardcoded "1m" (telemetry carries no period label).
- Dashboard has no auth (Tailscale-only posture, same as every REST endpoint — fix platform-wide with the kill-switch auth nit).

## Queued follow-ups (white cards, carried)

`wire-anomaly-guard-feeds` · `wire-companion-stops` · `wire-risk-overlay-state` (safety wiring trio — highest value) · `widen-scan-results-columns` · pre-existing v4 cards (`simulator-adaptation`, `scanner-ml-ranking`, v3 closeout pair, `temporal-scan-orchestration`, `esdb-role-decision`, regime/overfitting/shadow-deploy trio, `recommendation-engine`). Note: `verify-grafana-heartbeat-and-stale-alert` (v3 closeout card) is obsolete post-ADR-0005 — Grafana is decommissioned; suggest replacing it with a "verify Slack staleness alert in production" card.

## Gotchas for the next agent (carried forward + new)

- **Local Postgres shadow (NEW)**: brew `postgresql@16` LaunchAgent owns `localhost:5432`; Docker's postgres binds `*:5432`. Boot the server / run `task test:smoke` with `POSTGRES_HOST=$(ipconfig getifaddr en0)` or stop the brew service. Symptom: `role "grodt" does not exist`.
- **Leaked `go run` children (NEW)**: `pkill -f "go run"` kills the wrapper, not the compiled child holding ports 8080/5051 — kill by port: `kill $(lsof -ti :8080 -ti :5051)`. Bit this session twice (incl. a smoke-test leftover).
- **`task test:smoke` now runs on macOS** — perl `setsid` fallback added to the harness script.
- **`OPS_READER=fixture`** serves deterministic demo data on `/ops` (UI dev). It is an explicit opt-in; with telemetry down and no opt-in, `/ops` deliberately does not mount.
- **Frontend loop**: `task dev:ops` (templ watch + tailwind watch + server); `task gen:templ` + commit generated `*_templ.go` (guard: `test:templ-diff`); `task build:css` after class changes; `task toolchain:frontend` fetches the pinned Tailwind binary into gitignored `./bin`.
- **New test targets**: `test:telemetry` (registry race + store testcontainers), `test:ops` (handlers/scope/present/SSE + Pulse).
- Python suite discipline: zero pytest failures via `task test:python` (now without any OTel env prefix). Heartbeats/metrics go through `engine/telemetry_reporter.py`; `GRODT_TELEMETRY_URL` overrides the ingest base URL.
- `gh` is aliased to `git checkout` — use `command gh`.
- `task test` = Go tests in `src/go/backtester` only; broader targets listed above plus `test:model-diff` (needs server) and `test:smoke`.
- Halt state at `.safety/halt-state.json`; `miniconda3` symlink at repo root is deliberate; worktrees under `.claude/worktrees/`.
- Heartbeat identity (resolved cross-change): key = `(source, client_id, strategy)`, sources `go-server` / `python-client` / `datasource:<name>`.

## Review-nit inventory (carried from 2026-07-05, unchanged)

Kill switch: `/kill-switch/*` endpoints unauthenticated; no fsync before halt-file rename; orphan pending DB row on live halt rejection; option-assignment auto-closes error the tick during a halt; trades/hour guard trips on first trade with zero σ history. Risk overlay: empty EV map = family inactive; fail-permissive on DB errors is Warn-only; options notional lacks ×100 multiplier; all-non-positive equity disables the breaker. Fidelity: `Persist` unwired/untested; FillDelta averages signed legs. Full verdicts in the 2026-07-05 run transcripts.
