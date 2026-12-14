"""Unit tests for the staging-only read-only baseline collector."""
import importlib.util
from pathlib import Path
import unittest


SOURCE = Path(__file__).with_name("qnext_phase4_baseline.py")
SPEC = importlib.util.spec_from_file_location("qnext_baseline", SOURCE)
baseline = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(baseline)

LATENCY = ("tick_handle_latency", "publish_latency",
           "publish_to_ws_write_latency", "ws_write_latency")


def feed(observed=30, subscribers=1, samples=100, persistence_errors=0):
    return {"live_configured": True, "telemetry": {
        "providers": {"upstox": {"observed": observed}},
        "instruments": {"NSE:NIFTY50": {"last_processed_time_ms": 1_760_000_000_000}},
        "runtime": {
            "broker": {
                "streams": 29, "active_streams": 1, "subscribers": subscribers,
                "websocket_connections": 1, "slow_disconnects": 0,
                "coalesced_forming": 10, "dropped_forming": 0,
                **{key: {"samples": samples, "p50_us": 8,
                         "p95_us": 64, "p99_us": 128} for key in LATENCY},
                "details": [{"instrument_id": "SECRET:FOO", "stream_id": "XYZ"}],
            },
            "history": {"persistence": {"queued": 3, "pending": 0,
                                        "errors": persistence_errors,
                                        "last_error": "SECRET TOKEN"}},
            "capture": {"dropped": 0, "errors": 0},
        },
    }}


class BaselineTests(unittest.TestCase):
    def test_loopback_only_and_no_credentials(self):
        for url in ("http://127.0.0.1:18080", "http://localhost:18080",
                    "http://[::1]:18080"):
            self.assertEqual(baseline.require_loopback(url), url)
        for url in ("https://stage.digiti.in", "http://0.0.0.0:18080",
                    "http://localhost:18080/?secret=token",
                    "http://name:secret@localhost:18080"):
            with self.assertRaises(ValueError):
                baseline.require_loopback(url)

    def test_only_nonsecret_operational_fields_are_retained(self):
        sample = baseline.sanitize_feed(feed(), 1_760_000_000.01)
        self.assertEqual(sample["broker"]["subscribers"], 1)
        self.assertEqual(sample["latencies"]["tick_handle_latency"]["samples"], 100)
        self.assertEqual(sample["provider_observations"], 30)
        self.assertEqual(sample["persistence"]["errors"], 0)
        self.assertNotIn("instrument_id", str(sample))
        self.assertNotIn("SECRET", str(sample))
        self.assertNotIn("details", str(sample))

    def test_window_deltas_and_provisional_percentiles(self):
        first = baseline.sanitize_feed(feed(), 1_760_000_000)
        last = baseline.sanitize_feed(feed(observed=62, samples=116), 1_760_000_010)
        report = baseline.build_report({"version": "dev", "commit": "d74b82f100f2abcd"},
                                       [first, last], "d74b82f100f2")
        self.assertEqual(report["provider_observations_delta"], 32)
        self.assertEqual(report["latencies"]["publish_latency"]["new_samples"], 16)
        self.assertEqual(report["counter_deltas"]["slow_disconnects_delta"], 0)
        self.assertTrue(report["expected_commit_matched"])
        self.assertTrue(any("provisional" in w for w in report["warnings"]))
        self.assertTrue(any("cumulative" in n for n in report["notes"]))

    def test_persistence_peak_captures_transient_pressure(self):
        samples = [baseline.sanitize_feed(feed(), 1_760_000_000 + i) for i in range(3)]
        for sample, lag in zip(samples, (1, 35000, 2)):
            sample["persistence"]["flush_lag_ms"] = lag
        result = baseline.build_report({"commit": "abc"}, samples, "abc")
        self.assertEqual(result["persistence_peak_sampled"]["flush_lag_ms"], 35000)
        self.assertEqual(result["persistence"]["flush_lag_ms"], 2)
        del samples[1]["persistence"]["flush_lag_ms"]
        result = baseline.build_report({"commit": "abc"}, samples, "abc")
        self.assertIsNone(result["persistence_peak_sampled"]["flush_lag_ms"])

    def test_commit_mismatch_must_fail(self):
        a = baseline.sanitize_feed(feed(), 1_760_000_000)
        with self.assertRaisesRegex(ValueError, "Staging commit mismatch"):
            baseline.build_report({"commit": "wrong"}, [a, a], "d74b82f100f2")

    def test_missing_phase4_metric_fails_closed(self):
        f = feed()
        del f["telemetry"]["runtime"]["broker"]["publish_to_ws_write_latency"]
        with self.assertRaisesRegex(ValueError, "Phase 4 metrics missing"):
            baseline.sanitize_feed(f, 1_760_000_000)

    def test_capture_and_persistence_error_increments_warn(self):
        start = baseline.sanitize_feed(feed(), 1_760_000_000)
        end = baseline.sanitize_feed(feed(observed=90, samples=240,
                                          persistence_errors=1), 1_760_000_010)
        report = baseline.build_report({"commit": "d74b82f100f2"},
                                       [start, end], "d74b82f100f2")
        self.assertTrue(any("persistence.errors" in w for w in report["warnings"]))

    def test_http_bars_and_websocket_deltas_do_not_export_labels(self):
        first, last = feed(), feed(observed=90, samples=240)
        for payload, completed, duration, opened, errors in (
            (first, 10, 1000, 4, 0), (last, 15, 2500, 6, 1)
        ):
            runtime = payload["telemetry"]["runtime"]
            runtime["http_bars"] = {"started": completed, "completed": completed,
                                    "client_errors": 0, "server_errors": 0,
                                    "total_duration_us": duration, "in_flight": 0,
                                    "secret_url": "SECRET"}
            runtime["broker"]["websocket_opened"] = opened
            runtime["broker"]["websocket_write_errors"] = errors
        report = baseline.build_report({"commit": "abc"},
            [baseline.sanitize_feed(first, 1_760_000_000),
             baseline.sanitize_feed(last, 1_760_000_010)], "abc")
        self.assertEqual(report["http_bars"]["counter_deltas"]["completed"], 5)
        self.assertEqual(report["http_bars"]["mean_handler_us"], 300)
        self.assertEqual(report["counter_deltas"]["websocket_opened_delta"], 2)
        self.assertEqual(report["counter_deltas"]["websocket_write_errors_delta"], 1)
        self.assertNotIn("SECRET", str(report))

    def test_process_io_parse_and_reset_detection(self):
        parsed = baseline.parse_process_io("read_bytes: 100\nwrite_bytes: 200\nsyscr: 10\nsyscw: 20\ncancelled_write_bytes: -2\n")
        self.assertEqual(parsed, {"read_bytes": 100, "write_bytes": 200, "syscr": 10, "syscw": 20})
        self.assertEqual(baseline.parse_process_io("read_bytes: 0"), {})
        sample = baseline.sanitize_feed(feed(), 1_760_000_000)
        points = [{"cpu_ticks": i, "rss_bytes": 4096, "io": {k: n for k in baseline.IO_COUNTERS}}
                  for i, n in enumerate((100, 150, 200))]
        report = baseline.build_report({"commit": "abc"}, [sample, sample], "abc", points, 10)
        self.assertEqual(report["process"]["io"]["write_bytes_delta"], 100)
        points[1]["io"]["write_bytes"] = 10
        report = baseline.build_report({"commit": "abc"}, [sample, sample], "abc", points, 10)
        self.assertIsNone(report["process"]["io"]["write_bytes_delta"])
        self.assertTrue(any("I/O counters" in warning for warning in report["warnings"]))

    def test_diagnostic_redirect_rejected(self):
        self.assertIsNone(baseline.NoRedirect().redirect_request(None, None, 302, "Found", {}, "http://example.com"))

if __name__ == "__main__":
    unittest.main()
