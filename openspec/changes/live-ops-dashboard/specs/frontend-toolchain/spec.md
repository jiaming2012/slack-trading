## ADDED Requirements

### Requirement: templ code generation with committed output
The build SHALL generate Go code from `.templ` sources using a pinned templ version, and the generated `*_templ.go` files SHALL be committed so that `go build ./...` succeeds without the templ binary installed.

#### Scenario: Clean build without templ installed
- **WHEN** a checkout is built with `go build ./...` on a machine without the templ CLI
- **THEN** the build succeeds using the committed generated files

#### Scenario: Staleness guard
- **WHEN** `task test:templ-diff` runs after a `.templ` source was edited without regenerating
- **THEN** the task fails, reporting the stale generated file

### Requirement: Node-free CSS build
The stylesheet SHALL be built with the standalone Tailwind CLI (daisyUI plugin) from classes used in `.templ` sources. The repository SHALL NOT require a Node runtime or `node_modules` for any build or dev task.

#### Scenario: CSS build produces the served stylesheet
- **WHEN** `task build:css` runs
- **THEN** the output CSS is written into the embedded assets directory and contains only classes referenced by the templ sources plus the daisyUI theme

#### Scenario: No Node dependency
- **WHEN** the full build pipeline (`gen:templ`, `build:css`, `go build`) runs on a machine without Node installed
- **THEN** every step succeeds

### Requirement: Vendored, embedded static assets
htmx (core plus its SSE extension), Alpine.js, and TradingView Lightweight Charts SHALL be vendored at pinned versions inside the repository and served by the Go server via `go:embed`, along with the built CSS and self-hosted fonts. Dashboard pages SHALL NOT reference any third-party CDN at runtime.

#### Scenario: Self-contained binary serves all assets
- **WHEN** the server binary runs in a network-isolated environment and `/ops` is loaded
- **THEN** all scripts, styles, and fonts load from the server itself with no external requests

### Requirement: Taskfile wrappers for every toolchain entry point
Each toolchain operation SHALL have a Taskfile target: `gen:templ`, `build:css`, `dev:ops` (watch mode for templ + CSS + server), and `test:ops`.

#### Scenario: Dev watch loop
- **WHEN** `task dev:ops` is running and a `.templ` file is saved
- **THEN** code is regenerated, CSS rebuilt, and the running server serves the updated page on next request

### Requirement: Docker build integration
The production image build SHALL run templ generation and the CSS build before compiling the Go binary, producing an image that serves `/ops` with no additional assets mounted.

#### Scenario: Image serves the dashboard
- **WHEN** the production image is built and started with only its existing environment
- **THEN** `GET /ops` returns the rendered dashboard with styles and scripts resolving
