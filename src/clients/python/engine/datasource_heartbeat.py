"""Datasource heartbeat daemon thread.

Emits a heartbeat point to the internal telemetry store and a structured
log every 30 seconds to indicate a datasource script is alive. Follows the
same pattern as StrategyHeartbeat but with datasource-specific fields.
"""
import threading
import time
from datetime import datetime, timezone

from loguru import logger

from engine.telemetry_reporter import get_default_reporter

HEARTBEAT_INTERVAL_SECONDS = 30


class DatasourceHeartbeat:
    """Background daemon thread that emits heartbeat point + structured log.

    Usage:
        hb = DatasourceHeartbeat("polygon-options", symbol="AAPL")
        hb.start()
        # ... in datasource check loop ...
        hb.record_check()
        # ... on shutdown ...
        hb.stop()
    """

    def __init__(self, datasource_name: str, symbol: str = "", reporter=None):
        self.datasource_name = datasource_name
        self.symbol = symbol
        self.check_count = 0
        self.last_check_time = None
        self._stop_event = threading.Event()
        self._start_time = time.time()
        self._thread = None
        self._reporter = reporter

    def start(self):
        """Start the heartbeat daemon thread."""
        self._thread = threading.Thread(
            target=self._run,
            name=f"heartbeat-ds-{self.datasource_name}",
            daemon=True,
        )
        self._thread.start()

    def stop(self):
        """Stop the heartbeat thread (waits up to 2 seconds)."""
        self._stop_event.set()
        if self._thread is not None:
            self._thread.join(timeout=2)

    def record_check(self):
        """Record that a datasource check was performed."""
        self.check_count += 1
        self.last_check_time = datetime.now(timezone.utc).isoformat()

    def _get_reporter(self):
        if self._reporter is None:
            self._reporter = get_default_reporter()
        return self._reporter

    def _run(self):
        """Main heartbeat loop -- runs in daemon thread."""
        while not self._stop_event.wait(timeout=HEARTBEAT_INTERVAL_SECONDS):
            self._emit_heartbeat()

    def _emit_heartbeat(self):
        """Emit heartbeat telemetry point and structured log."""
        uptime_seconds = round(time.time() - self._start_time, 1)

        # Report to the internal telemetry store (fire-and-forget).
        self._get_reporter().datasource_heartbeat(self.datasource_name)

        # Emit structured log
        logger.info(
            "heartbeat | datasource={} checks={} uptime={}s symbol={}",
            self.datasource_name, self.check_count, uptime_seconds,
            self.symbol,
        )
