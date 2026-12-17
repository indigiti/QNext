import copy
import unittest
from qnext_compare_performance import compare, compare_ga
from qnext_phase4_baseline import LATENCIES


def report():
    broker = {"subscribers": 2, "active_streams": 3, "websocket_connections": 1}
    return {"schema": "qnext-phase4-staging-baseline-v1", "expected_commit_matched": True,
            "elapsed_seconds": 60, "provider_observations_delta": 6000,
            "workload": {"first_broker": broker, "last_broker": broker},
            "latencies": {name: {"new_samples": 150, "latest_p95_us": 64} for name in LATENCIES},
            "process": {"cpu_percent_one_core": 10, "rss_bytes_peak_sampled": 100000},
            "counter_deltas": {"slow_disconnects_delta": 0},
            "error_deltas": {"capture.errors": 0, "capture.dropped": 0, "persistence.errors": 0}}


class ComparisonTests(unittest.TestCase):
    def test_equivalent_and_regression(self):
        old = report()
        new = copy.deepcopy(old)
        self.assertEqual(compare(old, new)["status"], "PASS")
        new["process"]["rss_bytes_peak_sampled"] *= 2
        self.assertEqual(compare(old, new)["status"], "FAIL")

    def test_insufficient_traffic(self):
        new = report()
        new["provider_observations_delta"] = 0
        self.assertEqual(compare(report(), new)["status"], "INCONCLUSIVE")

    def test_different_workload(self):
        new = report()
        new["workload"]["last_broker"]["subscribers"] = 4
        self.assertEqual(compare(report(), new)["status"], "INCONCLUSIVE")

    def test_capture_loss(self):
        new = report()
        new["error_deltas"]["capture.dropped"] = 1
        self.assertEqual(compare(report(), new)["status"], "FAIL")

    def test_invalid_error_counters_cannot_pass(self):
        for value in (float("nan"), float("inf"), False, True, -1, None):
            with self.subTest(value=value):
                new = report()
                new["error_deltas"]["capture.dropped"] = value
                self.assertEqual(compare(report(), new)["status"], "INCONCLUSIVE")
                new = report()
                new["counter_deltas"]["slow_disconnects_delta"] = value
                self.assertEqual(compare(report(), new)["status"], "INCONCLUSIVE")

    def test_unhealthy_baseline_is_not_certifiable(self):
        old = report()
        old["error_deltas"]["persistence.errors"] = 1
        self.assertEqual(compare(old, report())["status"], "INCONCLUSIVE")

    def test_invalid_identity_or_workload_cannot_pass(self):
        new = report()
        new["expected_commit_matched"] = "false"
        self.assertEqual(compare(report(), new)["status"], "INCONCLUSIVE")
        old, new = report(), report()
        for r in (old, new):
            r["workload"]["first_broker"]["active_streams"] = -1
        self.assertEqual(compare(old, new)["status"], "INCONCLUSIVE")


class GAComparisonTests(unittest.TestCase):
    def fixtures(self):
        old, new = report(), report()
        for value, commit in ((old, "a" * 40), (new, "b" * 40)):
            value["commit"] = commit
            value["window"] = {"samples": 4}
            value["http_bars"] = {"counter_deltas": {
                "started": 120, "completed": 120, "client_errors": 0,
                "server_errors": 0, "total_duration_us": 120000}}
            value["counter_deltas"].update({"websocket_opened_delta": 0,
                "websocket_write_errors_delta": 0, "dropped_forming_delta": 0})
            value["persistence_peak_sampled"] = {"queued": 3, "pending": 5, "flush_lag_ms": 10, "oldest_pending_age_ms": 0}
        return old, new

    def compare(self, old, new):
        return compare_ga(old, new, "a" * 40, "b" * 40)

    def test_strict_complete_evidence(self):
        old, new = self.fixtures()
        self.assertEqual(self.compare(old, new)["status"], "PASS")

    def test_missing_or_reset_telemetry_is_inconclusive(self):
        old, new = self.fixtures()
        new["counter_deltas"]["websocket_opened_delta"] = -1
        self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")

    def test_no_rest_workload_is_inconclusive(self):
        old, new = self.fixtures()
        new["http_bars"]["counter_deltas"]["completed"] = 0
        self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")

    def test_storage_pressure_or_socket_write_failures_fail(self):
        old, new = self.fixtures()
        new["persistence_peak_sampled"]["flush_lag_ms"] = 30000
        self.assertEqual(self.compare(old, new)["status"], "FAIL")
        old, new = self.fixtures()
        new["counter_deltas"]["websocket_write_errors_delta"] = 1
        self.assertEqual(self.compare(old, new)["status"], "FAIL")

    def test_wrong_commit_and_rest_regression(self):
        old, new = self.fixtures()
        new["commit"] = "c" * 40
        self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")
        old, new = self.fixtures()
        new["http_bars"]["counter_deltas"]["total_duration_us"] *= 2
        self.assertEqual(self.compare(old, new)["status"], "FAIL")

    def test_rejected_requests_are_not_successful_workload(self):
        old, new = self.fixtures()
        new["http_bars"]["counter_deltas"]["client_errors"] = 120
        self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")

    def test_short_live_window_is_inconclusive(self):
        old, new = self.fixtures()
        new["elapsed_seconds"] = 10
        self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")

    def test_strict_io_evidence_and_regression(self):
        old, new = self.fixtures()
        def compare_io():
            return compare_ga(old, new, "a" * 40, "b" * 40, require_io=True)
        self.assertEqual(compare_io()["status"], "INCONCLUSIVE")
        for value in (old, new):
            value["process"]["io"] = {k: 1000 for k in
                ("read_bytes_delta", "write_bytes_delta", "syscr_delta", "syscw_delta")}
        self.assertEqual(compare_io()["status"], "PASS")
        new["process"]["io"]["write_bytes_delta"] = 2000
        self.assertEqual(compare_io()["status"], "FAIL")
        old["process"]["io"]["write_bytes_delta"] = 0
        self.assertEqual(compare_io()["status"], "INCONCLUSIVE")
        new["process"]["io"]["write_bytes_delta"] = 0
        self.assertEqual(compare_io()["status"], "PASS")

    def test_oldest_pending_final_gate(self):
        old, new = self.fixtures()
        new["persistence_peak_sampled"]["oldest_pending_age_ms"] = 31000
        self.assertEqual(self.compare(old, new)["status"], "FAIL")

    def test_missing_or_invalid_oldest_pending_age_is_inconclusive(self):
        for value in (None, float("nan"), float("inf"), False, -1):
            with self.subTest(value=value):
                old, new = self.fixtures()
                new["persistence_peak_sampled"]["oldest_pending_age_ms"] = value
                self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")
        old, new = self.fixtures()
        del new["persistence_peak_sampled"]["oldest_pending_age_ms"]
        self.assertEqual(self.compare(old, new)["status"], "INCONCLUSIVE")
