"""Strategy heartbeat daemon thread.

Emits a heartbeat point to the internal telemetry store and a structured
log every 30 seconds to indicate the strategy is alive. Mirrors the Go
server heartbeat pattern.
"""
import threading
import time
from datetime import datetime, timezone

from loguru import logger

from engine.telemetry_reporter import get_default_reporter

HEARTBEAT_INTERVAL_SECONDS = 30


class StrategyHeartbeat:
    """Background daemon thread that emits heartbeat point + structured log.

    Usage:
        hb = StrategyHeartbeat("covered-call")
        hb.start()
        # ... in tick loop ...
        hb.record_tick()
        hb.set_state("active")
        # ... on shutdown ...
        hb.stop()
    """

    def __init__(self, strategy_name: str, playground_id: str = "", client_id: str = "", reporter=None):
        self.strategy_name = strategy_name
        self.playground_id = playground_id
        self.client_id = client_id
        self.state = "idle"
        self.tick_count = 0
        self.last_tick_time = None
        self._stop_event = threading.Event()
        self._start_time = time.time()
        self._thread = None
        self._reporter = reporter

    def start(self):
        """Start the heartbeat daemon thread."""
        self._thread = threading.Thread(
            target=self._run,
            name=f"heartbeat-{self.strategy_name}",
            daemon=True,
        )
        self._thread.start()

    def stop(self):
        """Stop the heartbeat thread (waits up to 2 seconds)."""
        self._stop_event.set()
        if self._thread is not None:
            self._thread.join(timeout=2)

    def record_tick(self):
        """Record that a tick was processed."""
        self.tick_count += 1
        self.last_tick_time = datetime.now(timezone.utc).isoformat()

    def set_state(self, state: str):
        """Update the strategy state (e.g. 'active', 'idle')."""
        self.state = state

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
        self._get_reporter().strategy_heartbeat(
            client_id=self.client_id,
            strategy=self.strategy_name,
        )

        # Emit structured log
        logger.info(
            "heartbeat | strategy={} state={} ticks={} uptime={}s playground_id={} client_id={}",
            self.strategy_name, self.state, self.tick_count, uptime_seconds,
            self.playground_id, self.client_id,
        )
