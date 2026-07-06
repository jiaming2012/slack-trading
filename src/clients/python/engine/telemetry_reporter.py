"""Buffered, fire-and-forget HTTP reporter for the internal telemetry store.

Replaces the OTel SDK for Python strategy clients (ADR-0005). Points are
buffered in memory and POSTed in batches to the Go server's ingest endpoint:

    POST {base_url}/telemetry/v1/metrics
    {"points": [
      {"name": "grodt.signals.generated", "kind": "counter",
       "labels": {"signal_type": "covered_call"}, "value": 1},
      {"kind": "heartbeat",
       "labels": {"source": "python-client", "client_id": "py-cc-01",
                  "strategy": "OptionsStrategyBasic"}}
    ]}

Guarantees (spec: telemetry-recording / Python client reporter):
- Fire-and-forget: send failures NEVER raise into the strategy loop.
- On failure, points stay buffered up to ``max_buffer``; when full, the
  OLDEST points are dropped.
- A send failure is logged at most once per outage window, and recovery
  is logged once.
"""
import os
import threading
import time
from datetime import datetime, timezone

import requests
from loguru import logger

DEFAULT_FLUSH_INTERVAL_SECONDS = 10
DEFAULT_MAX_BUFFER = 1000
DEFAULT_TIMEOUT_SECONDS = 2.0
DEFAULT_OUTAGE_LOG_INTERVAL_SECONDS = 300  # log a failing endpoint at most once per 5 minutes

INGEST_PATH = "/telemetry/v1/metrics"

# Heartbeat source values — must match what the Go registry / live-ops
# fleet table key on (see openspec design: go-server, python-client,
# datasource:<name>).
SOURCE_PYTHON_CLIENT = "python-client"
DATASOURCE_SOURCE_PREFIX = "datasource:"


def derive_telemetry_base_url(server_url: str = None) -> str:
    """Derive the telemetry ingest base URL from what callers already know.

    Precedence:
    1. ``GRODT_TELEMETRY_URL`` env var (explicit override).
    2. ``server_url`` argument (the Twirp host callers already hold) with
       the Twirp port 5051 swapped for the REST port 8080 — the ingest
       endpoint is mounted on the REST mux.
    3. ``TWIRP_HOST`` env var, same port swap.
    4. ``http://localhost:8080``.
    """
    explicit = os.getenv("GRODT_TELEMETRY_URL")
    if explicit:
        return explicit.rstrip("/")

    candidate = server_url or os.getenv("TWIRP_HOST")
    if candidate:
        return candidate.rstrip("/").replace(":5051", ":8080")

    return "http://localhost:8080"


class TelemetryReporter:
    """Buffered fire-and-forget reporter posting to the ingest endpoint.

    Usage::

        reporter = TelemetryReporter(derive_telemetry_base_url())
        reporter.counter("grodt.signals.generated", labels={"signal_type": "cc"})
        reporter.gauge("grodt.strategy.equity", 51234.5)
        reporter.strategy_heartbeat(client_id="py-cc-01", strategy="CoveredCall")
        reporter.datasource_heartbeat("polygon")
        ...
        reporter.stop()  # optional; daemon thread dies with the process
    """

    def __init__(
        self,
        base_url: str,
        flush_interval_seconds: float = DEFAULT_FLUSH_INTERVAL_SECONDS,
        max_buffer: int = DEFAULT_MAX_BUFFER,
        timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS,
        outage_log_interval_seconds: float = DEFAULT_OUTAGE_LOG_INTERVAL_SECONDS,
        auto_flush: bool = True,
    ):
        self.base_url = base_url.rstrip("/")
        self.flush_interval_seconds = flush_interval_seconds
        self.max_buffer = max_buffer
        self.timeout_seconds = timeout_seconds
        self.outage_log_interval_seconds = outage_log_interval_seconds

        self._buffer = []
        self._lock = threading.Lock()
        self._stop_event = threading.Event()
        self._thread = None

        # Outage-window logging state.
        self._outage_active = False
        self._last_outage_log_at = 0.0

        if auto_flush:
            self._start_flush_thread()

    # ------------------------------------------------------------------
    # Convenience recording methods — pure in-memory enqueue, never raise.
    # ------------------------------------------------------------------

    def counter(self, name: str, labels: dict = None, value: float = 1):
        """Record a counter increment."""
        self._enqueue({
            "name": name,
            "kind": "counter",
            "labels": dict(labels or {}),
            "value": float(value),
            "timestamp": _rfc3339_now(),
        })

    def gauge(self, name: str, value: float, labels: dict = None):
        """Record a gauge sample."""
        self._enqueue({
            "name": name,
            "kind": "gauge",
            "labels": dict(labels or {}),
            "value": float(value),
            "timestamp": _rfc3339_now(),
        })

    def strategy_heartbeat(self, client_id: str, strategy: str):
        """Record a strategy heartbeat (source=python-client)."""
        self._enqueue({
            "kind": "heartbeat",
            "labels": {
                "source": SOURCE_PYTHON_CLIENT,
                "client_id": client_id or "",
                "strategy": strategy or "",
            },
            "timestamp": _rfc3339_now(),
        })

    def datasource_heartbeat(self, name: str):
        """Record a datasource heartbeat (source=datasource:<name>)."""
        self._enqueue({
            "kind": "heartbeat",
            "labels": {
                "source": f"{DATASOURCE_SOURCE_PREFIX}{name}",
            },
            "timestamp": _rfc3339_now(),
        })

    # ------------------------------------------------------------------
    # Lifecycle
    # ------------------------------------------------------------------

    def flush(self):
        """Attempt to send everything buffered. Never raises."""
        try:
            self._flush_once()
        except Exception:
            # Belt and braces: _flush_once already swallows send errors;
            # nothing here may ever reach the strategy loop.
            logger.opt(exception=True).debug("telemetry: unexpected error in flush")

    def stop(self):
        """Stop the background flush thread and attempt a final flush."""
        self._stop_event.set()
        if self._thread is not None:
            self._thread.join(timeout=self.timeout_seconds + 1)
        self.flush()

    # ------------------------------------------------------------------
    # Internals
    # ------------------------------------------------------------------

    def _enqueue(self, point: dict):
        with self._lock:
            self._buffer.append(point)
            if len(self._buffer) > self.max_buffer:
                # Drop OLDEST points.
                del self._buffer[: len(self._buffer) - self.max_buffer]

    def _start_flush_thread(self):
        self._thread = threading.Thread(
            target=self._run,
            name="telemetry-reporter",
            daemon=True,
        )
        self._thread.start()

    def _run(self):
        while not self._stop_event.wait(timeout=self.flush_interval_seconds):
            self.flush()

    def _flush_once(self):
        with self._lock:
            if not self._buffer:
                return
            batch = self._buffer
            self._buffer = []

        try:
            resp = requests.post(
                self.base_url + INGEST_PATH,
                json={"points": batch},
                timeout=self.timeout_seconds,
            )
        except Exception as e:
            self._requeue(batch)
            self._log_send_failure(e)
            return

        if resp.status_code == 200:
            self._log_recovery_if_needed()
            try:
                rejected = resp.json().get("rejected", [])
            except Exception:
                rejected = []
            if rejected:
                logger.debug(
                    "telemetry: server rejected {}/{} points (first: {})",
                    len(rejected), len(batch), rejected[0].get("reason", "?"),
                )
        elif resp.status_code >= 500:
            # Server-side trouble: keep the points and retry later.
            self._requeue(batch)
            self._log_send_failure(f"HTTP {resp.status_code}")
        else:
            # 4xx: our payload is at fault — retrying will not help.
            # The endpoint itself is reachable, so treat as recovered.
            self._log_recovery_if_needed()
            logger.warning(
                "telemetry: ingest returned HTTP {} — dropping {} points",
                resp.status_code, len(batch),
            )

    def _requeue(self, batch: list):
        """Put a failed batch back at the FRONT of the buffer (it holds the
        oldest points), then trim oldest-first to max_buffer."""
        with self._lock:
            self._buffer[0:0] = batch
            if len(self._buffer) > self.max_buffer:
                del self._buffer[: len(self._buffer) - self.max_buffer]

    def _log_send_failure(self, err):
        now = time.monotonic()
        should_log = (
            not self._outage_active
            or (now - self._last_outage_log_at) >= self.outage_log_interval_seconds
        )
        self._outage_active = True
        if should_log:
            self._last_outage_log_at = now
            logger.warning(
                "telemetry: send to {} failed ({}); buffering points, further "
                "failures suppressed for {}s",
                self.base_url + INGEST_PATH, err, self.outage_log_interval_seconds,
            )

    def _log_recovery_if_needed(self):
        if self._outage_active:
            self._outage_active = False
            logger.info("telemetry: send to {} recovered", self.base_url + INGEST_PATH)


def _rfc3339_now() -> str:
    """Current UTC time as RFC3339 (Go time.RFC3339-parseable)."""
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


_default_reporter = None
_default_reporter_lock = threading.Lock()


def get_default_reporter() -> TelemetryReporter:
    """Shared process-wide reporter, base URL derived from the environment.

    Heartbeat daemons and the trading engine use this when no explicit
    reporter is passed, so one buffered pipeline serves the whole process.
    """
    global _default_reporter
    with _default_reporter_lock:
        if _default_reporter is None:
            _default_reporter = TelemetryReporter(derive_telemetry_base_url())
        return _default_reporter
