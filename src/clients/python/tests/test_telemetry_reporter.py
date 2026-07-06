"""Unit tests for engine/telemetry_reporter.py.

Uses a stdlib http.server on an ephemeral port as a fake ingest endpoint.
Covers: batch POST body shape (counter, gauge, heartbeat), fire-and-forget
on connection failure, drop-oldest on buffer overflow, one-log-per-outage-
window behavior, and the heartbeat convenience methods' required labels.
"""
import json
import socket
import threading
import time
from datetime import datetime
from http.server import BaseHTTPRequestHandler, HTTPServer

import pytest
from loguru import logger as loguru_logger

from engine.telemetry_reporter import (
    TelemetryReporter,
    derive_telemetry_base_url,
)


# ---------------------------------------------------------------------------
# Fake ingest server
# ---------------------------------------------------------------------------

class FakeIngestServer:
    """Minimal fake of POST /telemetry/v1/metrics capturing request bodies."""

    def __init__(self):
        self.requests = []  # list of (path, parsed_json_body)

        captured = self.requests

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):  # noqa: N802 (stdlib API)
                length = int(self.headers.get("Content-Length", 0))
                body = json.loads(self.rfile.read(length)) if length else {}
                captured.append((self.path, body))
                accepted = len(body.get("points", []))
                payload = json.dumps({"accepted": accepted, "rejected": []}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, *args):  # silence stderr chatter
                pass

        self._server = HTTPServer(("127.0.0.1", 0), Handler)
        self.base_url = f"http://127.0.0.1:{self._server.server_port}"
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()

    def stop(self):
        self._server.shutdown()
        self._server.server_close()

    @property
    def points(self):
        pts = []
        for _, body in self.requests:
            pts.extend(body.get("points", []))
        return pts


@pytest.fixture
def fake_server():
    server = FakeIngestServer()
    yield server
    server.stop()


def _free_port_url() -> str:
    """URL to a port that is guaranteed closed (connection refused)."""
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return f"http://127.0.0.1:{port}"


def _make_reporter(base_url, **kwargs):
    kwargs.setdefault("auto_flush", False)  # deterministic: tests drive flush()
    kwargs.setdefault("timeout_seconds", 1.0)
    return TelemetryReporter(base_url, **kwargs)


# ---------------------------------------------------------------------------
# Batch POST body shape
# ---------------------------------------------------------------------------

class TestBatchBodyShape:
    def test_posts_all_three_kinds_in_one_batch(self, fake_server):
        reporter = _make_reporter(fake_server.base_url)
        reporter.counter("grodt.signals.generated", labels={"signal_type": "covered_call"})
        reporter.gauge("grodt.strategy.equity", 51234.5, labels={"strategy": "cc"})
        reporter.strategy_heartbeat(client_id="py-cc-01", strategy="CoveredCall")
        reporter.flush()

        assert len(fake_server.requests) == 1
        path, body = fake_server.requests[0]
        assert path == "/telemetry/v1/metrics"
        points = body["points"]
        assert len(points) == 3

        counter, gauge, heartbeat = points
        assert counter["kind"] == "counter"
        assert counter["name"] == "grodt.signals.generated"
        assert counter["labels"] == {"signal_type": "covered_call"}
        assert counter["value"] == 1.0

        assert gauge["kind"] == "gauge"
        assert gauge["name"] == "grodt.strategy.equity"
        assert gauge["value"] == 51234.5
        assert gauge["labels"] == {"strategy": "cc"}

        assert heartbeat["kind"] == "heartbeat"
        assert "name" not in heartbeat or not heartbeat["name"]

        # Timestamps must be RFC3339-parseable.
        for p in points:
            datetime.fromisoformat(p["timestamp"])

    def test_counter_custom_value(self, fake_server):
        reporter = _make_reporter(fake_server.base_url)
        reporter.counter("grodt.candles.received", value=5)
        reporter.flush()
        assert fake_server.points[0]["value"] == 5.0

    def test_flush_with_empty_buffer_posts_nothing(self, fake_server):
        reporter = _make_reporter(fake_server.base_url)
        reporter.flush()
        assert fake_server.requests == []

    def test_buffer_empties_after_successful_send(self, fake_server):
        reporter = _make_reporter(fake_server.base_url)
        reporter.counter("a")
        reporter.flush()
        reporter.flush()
        assert len(fake_server.requests) == 1


# ---------------------------------------------------------------------------
# Fire-and-forget on connection failure
# ---------------------------------------------------------------------------

class TestFireAndForget:
    def test_flush_never_raises_when_endpoint_down(self):
        reporter = _make_reporter(_free_port_url())
        reporter.counter("grodt.signals.generated")
        reporter.flush()  # must not raise

    def test_recording_is_fast_when_endpoint_down(self):
        # Enqueue is pure memory — the strategy loop's timing must be
        # unaffected by a dead endpoint.
        reporter = _make_reporter(_free_port_url())
        start = time.perf_counter()
        for _ in range(100):
            reporter.counter("grodt.ticks")
        elapsed = time.perf_counter() - start
        assert elapsed < 0.1, f"enqueue too slow with endpoint down: {elapsed:.3f}s"

    def test_points_stay_buffered_and_send_after_recovery(self, fake_server):
        # Point at a dead port first, then "recover" by swapping the URL to
        # a live server — buffered points must arrive.
        reporter = _make_reporter(_free_port_url())
        reporter.counter("grodt.signals.generated")
        reporter.flush()  # fails, point re-buffered

        reporter.base_url = fake_server.base_url
        reporter.flush()

        assert len(fake_server.points) == 1
        assert fake_server.points[0]["name"] == "grodt.signals.generated"

    def test_convenience_methods_never_raise(self):
        reporter = _make_reporter(_free_port_url())
        reporter.counter("a")
        reporter.gauge("b", 1.0)
        reporter.strategy_heartbeat(client_id="c1", strategy="s1")
        reporter.datasource_heartbeat("polygon")
        reporter.flush()
        reporter.stop()


# ---------------------------------------------------------------------------
# Drop-oldest on buffer overflow
# ---------------------------------------------------------------------------

class TestDropOldest:
    def test_overflow_drops_oldest_points(self):
        reporter = _make_reporter(_free_port_url(), max_buffer=5)
        for i in range(10):
            reporter.counter(f"metric.{i}")
        names = [p["name"] for p in reporter._buffer]
        assert names == [f"metric.{i}" for i in range(5, 10)]

    def test_overflow_after_failed_flush_drops_oldest(self, fake_server):
        reporter = _make_reporter(_free_port_url(), max_buffer=4)
        for i in range(3):
            reporter.counter(f"old.{i}")
        reporter.flush()  # fails; old.0-2 re-buffered

        for i in range(3):
            reporter.counter(f"new.{i}")

        # Cap is 4: the two oldest (old.0, old.1) must have been dropped.
        reporter.base_url = fake_server.base_url
        reporter.flush()
        names = [p["name"] for p in fake_server.points]
        assert names == ["old.2", "new.0", "new.1", "new.2"]


# ---------------------------------------------------------------------------
# One log per outage window + recovery log
# ---------------------------------------------------------------------------

class TestOutageLogging:
    def _capture_logs(self):
        records = []
        sink_id = loguru_logger.add(
            lambda m: records.append(m.record),
            level="INFO",
            filter=lambda r: r["message"].startswith("telemetry:"),
        )
        return records, sink_id

    def test_failure_logged_once_per_outage_window(self):
        records, sink_id = self._capture_logs()
        try:
            reporter = _make_reporter(
                _free_port_url(), outage_log_interval_seconds=3600
            )
            for _ in range(5):
                reporter.counter("x")
                reporter.flush()  # all fail
        finally:
            loguru_logger.remove(sink_id)

        warnings = [r for r in records if r["level"].name == "WARNING"]
        assert len(warnings) == 1

    def test_failure_logged_again_after_window_elapses(self):
        records, sink_id = self._capture_logs()
        try:
            reporter = _make_reporter(
                _free_port_url(), outage_log_interval_seconds=0.2
            )
            reporter.counter("x")
            reporter.flush()
            time.sleep(0.25)
            reporter.counter("y")
            reporter.flush()
        finally:
            loguru_logger.remove(sink_id)

        warnings = [r for r in records if r["level"].name == "WARNING"]
        assert len(warnings) == 2

    def test_recovery_logged_once(self, fake_server):
        records, sink_id = self._capture_logs()
        try:
            reporter = _make_reporter(
                _free_port_url(), outage_log_interval_seconds=3600
            )
            reporter.counter("x")
            reporter.flush()  # fail -> outage

            reporter.base_url = fake_server.base_url
            reporter.counter("y")
            reporter.flush()  # success -> recovery log
            reporter.counter("z")
            reporter.flush()  # success again -> no second recovery log
        finally:
            loguru_logger.remove(sink_id)

        recoveries = [r for r in records if "recovered" in r["message"]]
        assert len(recoveries) == 1


# ---------------------------------------------------------------------------
# Heartbeat convenience methods
# ---------------------------------------------------------------------------

class TestHeartbeatLabels:
    def test_strategy_heartbeat_labels(self, fake_server):
        reporter = _make_reporter(fake_server.base_url)
        reporter.strategy_heartbeat(client_id="py-cc-01", strategy="OptionsStrategyBasic")
        reporter.flush()

        point = fake_server.points[0]
        assert point["kind"] == "heartbeat"
        assert point["labels"]["source"] == "python-client"
        assert point["labels"]["client_id"] == "py-cc-01"
        assert point["labels"]["strategy"] == "OptionsStrategyBasic"

    def test_datasource_heartbeat_labels(self, fake_server):
        reporter = _make_reporter(fake_server.base_url)
        reporter.datasource_heartbeat("polygon")
        reporter.flush()

        point = fake_server.points[0]
        assert point["kind"] == "heartbeat"
        assert point["labels"]["source"] == "datasource:polygon"


# ---------------------------------------------------------------------------
# Background flush thread
# ---------------------------------------------------------------------------

class TestBackgroundFlush:
    def test_daemon_thread_flushes_on_interval(self, fake_server):
        reporter = TelemetryReporter(
            fake_server.base_url,
            flush_interval_seconds=0.05,
            timeout_seconds=1.0,
        )
        try:
            assert reporter._thread is not None
            assert reporter._thread.daemon is True
            reporter.counter("bg.metric")
            deadline = time.time() + 2
            while time.time() < deadline and not fake_server.points:
                time.sleep(0.02)
            assert [p["name"] for p in fake_server.points] == ["bg.metric"]
        finally:
            reporter.stop()

    def test_stop_performs_final_flush(self, fake_server):
        reporter = TelemetryReporter(
            fake_server.base_url,
            flush_interval_seconds=3600,  # never fires on its own
            timeout_seconds=1.0,
        )
        reporter.counter("final.metric")
        reporter.stop()
        assert [p["name"] for p in fake_server.points] == ["final.metric"]


# ---------------------------------------------------------------------------
# Base URL derivation
# ---------------------------------------------------------------------------

class TestDeriveBaseUrl:
    def test_explicit_env_override_wins(self, monkeypatch):
        monkeypatch.setenv("GRODT_TELEMETRY_URL", "http://tele.example:9999/")
        assert derive_telemetry_base_url("http://x:5051") == "http://tele.example:9999"

    def test_server_url_swaps_twirp_port_for_rest(self, monkeypatch):
        monkeypatch.delenv("GRODT_TELEMETRY_URL", raising=False)
        assert derive_telemetry_base_url("http://159.89.226.131:5051") == "http://159.89.226.131:8080"

    def test_twirp_host_env_fallback(self, monkeypatch):
        monkeypatch.delenv("GRODT_TELEMETRY_URL", raising=False)
        monkeypatch.setenv("TWIRP_HOST", "http://localhost:5051")
        assert derive_telemetry_base_url() == "http://localhost:8080"

    def test_default_localhost(self, monkeypatch):
        monkeypatch.delenv("GRODT_TELEMETRY_URL", raising=False)
        monkeypatch.delenv("TWIRP_HOST", raising=False)
        assert derive_telemetry_base_url() == "http://localhost:8080"
