"""Tests for engine/heartbeat.py StrategyHeartbeat daemon thread."""
import time

from unittest.mock import MagicMock

from engine.heartbeat import StrategyHeartbeat


class TestStrategyHeartbeatConstruction:
    def test_uses_injected_reporter(self):
        reporter = MagicMock()
        hb = StrategyHeartbeat("test-strategy", reporter=reporter)
        assert hb._get_reporter() is reporter

    def test_lazily_falls_back_to_default_reporter(self):
        # Constructing without a reporter must not touch the network or
        # create the shared reporter — only _get_reporter() resolves it.
        hb = StrategyHeartbeat("test-strategy")
        assert hb._reporter is None


class TestStrategyHeartbeatLifecycle:
    def test_start_creates_daemon_thread(self):
        hb = StrategyHeartbeat("test-strategy", reporter=MagicMock())
        hb.start()
        assert hb._thread is not None
        assert hb._thread.is_alive()
        assert hb._thread.daemon is True
        hb.stop()

    def test_stop_terminates_thread(self):
        hb = StrategyHeartbeat("test-strategy", reporter=MagicMock())
        hb.start()
        assert hb._thread.is_alive()
        hb.stop()
        time.sleep(0.2)
        assert not hb._thread.is_alive()


class TestStrategyHeartbeatState:
    def test_record_tick_increments_count(self):
        hb = StrategyHeartbeat("test-strategy", reporter=MagicMock())
        assert hb.tick_count == 0
        assert hb.last_tick_time is None
        hb.record_tick()
        assert hb.tick_count == 1
        assert hb.last_tick_time is not None
        hb.record_tick()
        assert hb.tick_count == 2

    def test_set_state_updates_state(self):
        hb = StrategyHeartbeat("test-strategy", reporter=MagicMock())
        assert hb.state == "idle"
        hb.set_state("active")
        assert hb.state == "active"


class TestStrategyHeartbeatEmission:
    def test_emit_reports_strategy_heartbeat(self):
        reporter = MagicMock()
        hb = StrategyHeartbeat("test-strategy", client_id="py-cc-01", reporter=reporter)
        hb._emit_heartbeat()
        reporter.strategy_heartbeat.assert_called_once_with(
            client_id="py-cc-01",
            strategy="test-strategy",
        )


class TestStrategyHeartbeatLogging:
    def test_emits_structured_log(self):
        # Commit 72da6a35 switched the heartbeat logger from stdlib logging to
        # loguru, so caplog (which captures stdlib records) no longer sees it.
        # Capture the loguru record directly and assert the emitted message
        # carries the strategy/state/tick fields.
        from loguru import logger as loguru_logger

        captured = []
        sink_id = loguru_logger.add(lambda m: captured.append(m.record), level="INFO")
        try:
            hb = StrategyHeartbeat("test-strategy", reporter=MagicMock())
            hb.set_state("active")
            hb.record_tick()

            hb._emit_heartbeat()
        finally:
            loguru_logger.remove(sink_id)

        heartbeat_msgs = [r["message"] for r in captured if r["message"].startswith("heartbeat")]
        assert len(heartbeat_msgs) >= 1
        msg = heartbeat_msgs[-1]
        assert "strategy=test-strategy" in msg
        assert "state=active" in msg
        assert "ticks=1" in msg
        assert "uptime=" in msg
