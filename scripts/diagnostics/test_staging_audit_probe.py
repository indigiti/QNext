"""Test the read-only staging acceptance probe without contacting staging."""
import json
import os
import subprocess
import tempfile
import unittest
from urllib import error
from pathlib import Path
from unittest.mock import patch

from scripts.diagnostics import staging_audit_probe as probe


class StagingProbeTests(unittest.TestCase):
    def fake_fetch(self, base, path, timeout):
        if path == "/qnext-release.json":
            return (200, b'{"version":"abcdef123456","commit":"abcdef1234567890abcdef1234567890abcdef12"}', "application/json")
        if path in ("/", "/admin/"):
            return (200, b"<html><body>QNext</body></html>", "text/html")
        if path.startswith("/admin/api/"):
            if "route=%2Fsession" in path:
                return (200, b'{"authenticated":false}', "application/json")
            return (403, b'{"error":"forbidden"}', "application/json")
        if path.startswith("/api/v1/timeframes/"):
            return (200, b'{"timeframes":["1m"]}', "application/json")
        if path.startswith("/api/v1/symbols/"):
            symbols = [
                {"ticker": "NSE:NIFTY", "instrument_id": "NSE:NIFTY50"},
                {"ticker": "QNEXT:NIFTY-SYN", "instrument_id": "QNEXT:NIFTY-SYN"},
                {"ticker": "QNEXT:NIFTY-SYN+", "instrument_id": "QNEXT:NIFTY-SYN+"},
            ]
            return (200, json.dumps({"symbols": symbols}).encode(), "application/json")
        if path.startswith("/api/v1/workspace-settings/"):
            return (200, b'{"chartEngine":"vela"}', "application/json")
        if path.startswith("/api/v1/feed-status/"):
            return (200, b'{"ok":true}', "application/json")
        if path.startswith("/api/v1/paper-markers/"):
            return (200, b'{"available":false,"enabled":false,"markers":[]}', "application/json")
        if path.startswith("/api/v1/bars/"):
            bars = [
                {"time": 1700000000000, "open": 100, "high": 103, "low": 98, "close": 101, "volume": 42},
                {"time": 1700000060000, "open": 101, "high": 104, "low": 100, "close": 103, "volume": 13},
            ]
            return (200, json.dumps({"bars": bars}).encode(), "application/json")
        raise AssertionError("unexpected request: " + path)

    def test_read_only_clean_smoke(self):
        with patch.object(probe, "fetch", side_effect=self.fake_fetch):
            checks = probe.inspect("https://test.example/qnext", 1, public_markers=False)
        self.assertTrue(checks)
        self.assertTrue(all(x["result"] == "PASS" for x in checks), checks)
        self.assertEqual(
            len([x for x in checks if x["check"].startswith("historical ") and x["result"] == "PASS"]),
            3,
        )


    def test_edge_denial_is_inconclusive_not_missing_symbols(self):
        with patch.object(probe, "fetch", return_value=(403, b"<html>Denied</html>", "text/html")) as fetch:
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertTrue(all(x["result"] == "INCONCLUSIVE" for x in checks), checks)
        self.assertFalse(any("/api/v1/bars/" in call.args[1] for call in fetch.call_args_list))
        self.assertEqual(len([x for x in checks if x["check"].startswith("historical ")]), 3)

    def test_transport_failure_is_not_application_failure(self):
        with patch.object(probe, "fetch", side_effect=error.URLError("network unavailable")):
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertTrue(all(x["result"] == "INCONCLUSIVE" for x in checks), checks)

    def test_http_server_error_remains_failure(self):
        def fetch(base, path, timeout):
            if path == "/api/v1/symbols/":
                return 500, b"server error", "text/plain"
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=fetch):
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertTrue(any(x["check"] == "public symbol catalog" and x["result"] == "FAIL" for x in checks))
        self.assertTrue(all(x["result"] == "INCONCLUSIVE" for x in checks if x["check"].startswith("historical ")))

    def test_actual_missing_symbol_remains_failure(self):
        def fetch(base, path, timeout):
            if path == "/api/v1/symbols/":
                return 200, b'{"symbols":[]}', "application/json"
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=fetch):
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertEqual(len([x for x in checks if x["check"].startswith("historical ") and x["result"] == "FAIL"]), 3)

    def test_vela_primary_required(self):
        def fetch(base, path, timeout):
            if path == "/api/v1/workspace-settings/":
                return 200, b'{"chartEngine":"lightweight"}', "application/json"
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=fetch):
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertTrue(any(x["check"] == "Vela primary chart engine" and x["result"] == "FAIL" for x in checks))

    def test_cli_exit_codes_fail_closed(self):
        for checks, expected in (
            ([{"check": "fixture", "result": "PASS"}], 0),
            ([{"check": "fixture", "result": "INCONCLUSIVE"}], 2),
            ([{"check": "fixture", "result": "INCONCLUSIVE"}, {"check": "fixture", "result": "FAIL"}], 1),
            ([], 2),
        ):
            with self.subTest(expected=expected), patch.object(probe, "inspect", return_value=checks), patch("sys.argv", ["probe"]):
                self.assertEqual(probe.main(), expected)

    def test_mismatched_staging_commit_is_not_accepted(self):
        with patch.object(probe, "fetch", side_effect=self.fake_fetch):
            checks = probe.inspect("https://test.example/qnext", 1, public_markers=False,
                                   expected_commit="0000000000000000000000000000000000000000")
        self.assertTrue(any(x["check"] == "deployed commit identity" and x["result"] == "FAIL"
                            for x in checks), checks)

    def test_invalid_revision_is_not_certified(self):
        def fetch(base, path, timeout):
            if path == "/qnext-release.json":
                return (200, b'{"version":"bad","commit":"unknown"}', "application/json")
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=fetch):
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertTrue(any(x["check"] == "deployed commit identity" and x["result"] == "FAIL"
                            for x in checks))

    def test_anonymous_authenticated_session_fails(self):
        def fetch(base, path, timeout):
            if "route=%2Fsession" in path:
                return (200, b'{"authenticated":true}', "application/json")
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=fetch):
            checks = probe.inspect("https://test.example/qnext", 1, False)
        self.assertTrue(any(x["check"] == "anonymous admin session isolation" and x["result"] == "FAIL"
                            for x in checks))

    def test_empty_history_is_a_failure_not_a_pass(self):
        def empty_fetch(base, path, timeout):
            if path.startswith("/api/v1/bars/"):
                return (200, b'{"bars":[]}', "application/json")
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=empty_fetch):
            checks = probe.inspect("https://test.example/qnext", 1, public_markers=False)
        self.assertEqual(
            len([x for x in checks if x["check"].startswith("historical ") and x["result"] == "FAIL"]),
            3,
        )

    def test_market_candle_validation(self):
        good = [
            {"time": 1700000000000, "open": 100, "high": 101, "low": 99, "close": 100, "volume": 0},
            {"time": 1700000060000, "open": 101, "high": 102, "low": 100, "close": 101, "volume": 10},
        ]
        probe.validate_bars(good, "NIFTY")
        with self.assertRaisesRegex(ValueError, "non-increasing"):
            probe.validate_bars([good[0], good[0]], "NIFTY")
        with self.assertRaisesRegex(ValueError, "OHLC invariant"):
            probe.validate_bars([dict(good[0], high=98)], "NIFTY")
        with self.assertRaisesRegex(ValueError, "volume"):
            probe.validate_bars([dict(good[0], volume=-1)], "NIFTY")
        with self.assertRaisesRegex(ValueError, "volumes unavailable"):
            probe.validate_bars([dict(good[0], volume=None)], "NIFTY")

    def test_synthetic_symbol_classification(self):
        self.assertEqual(probe.classify_nifty("QNEXT:NIFTY-SYN+"), "NIFTY SYN+")
        self.assertEqual(probe.classify_nifty("QNEXT:NIFTY-SYN"), "NIFTY SYN")
        self.assertEqual(probe.classify_nifty("NSE:NIFTY"), "NIFTY")
        self.assertIsNone(probe.classify_nifty("NSE:BANKNIFTY"))

    def test_admin_mutation_helpers_include_browser_csrf_header(self):
        # Prevent recurrence: distinct panel request helpers used to miss this
        # header, making legitimate cookie-authenticated POST operations fail.
        repo = Path(__file__).resolve().parents[2]
        helpers = (
            "apps/ops-console/src/api.ts",
            "apps/ops-console/src/admin-bootstrap.ts",
            "apps/ops-console/src/admin-access.ts",
            "apps/ops-console/src/intelligence-panel.mts",
            "apps/ops-console/src/intelligence-lab-panel.mts",
            "apps/ops-console/src/syn-plus-panel.ts",
        )
        for name in helpers:
            with self.subTest(name=name):
                contents = (repo / name).read_text(encoding="utf-8")
                if not name.endswith("/api.ts"):
                    # These panels must delegate to the tested shared client,
                    # not maintain their own potentially header-less fetch.
                    self.assertIn("OpsAPI", contents)
                    self.assertRegex(contents, r"\.request<")
                    self.assertNotRegex(contents, r"\bfetch\s*\(")
                    shared = (repo / "apps/ops-console/src/api.ts").read_text(encoding="utf-8")
                    self.assertIn("headers.set('X-QNext-Admin-Request', '1')", shared)
                else:
                    self.assertIn("X-QNext-Admin-Request", contents)

    def test_supervisor_receipts_verify_actual_command_result(self):
        # Execute the real claim/receipt workflow with isolated fixture
        # service functions. No signals or network calls to a real runtime.
        repo = Path(__file__).resolve().parents[2]
        for healthy, expected in ((True, "SUCCEEDED"), (False, "FAILED")):
            with self.subTest(healthy=healthy), tempfile.TemporaryDirectory() as root:
                run = Path(root) / "run"
                run.mkdir()
                request_id = "a" * 32
                (run / "control-request").write_text("start\n")
                (run / "control-operation.json").write_text(json.dumps({
                    "request_id": request_id, "action": "start", "state": "QUEUED",
                    "requested_at": "2026-12-12T00:00:00Z", "checked_at": "2026-12-12T00:00:00Z",
                }))
                script = """
source <(sed '/^action=/,$d' deploy/qnext-ops-user)
start_service() { return 0; }
is_running() { return 0; }
runtime_binary_current() { return 0; }
market_healthy() { return "$HEALTH_RESULT"; }
sleep() { :; }
process_control_request
"""
                result = subprocess.run(["bash", "-c", script], cwd=repo,
                    env={**os.environ, "QNEXT_PRIVATE_ROOT": root, "HEALTH_RESULT": "0" if healthy else "1"},
                    capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 0, result.stderr)
                receipt = json.loads((run / "control-operation.json").read_text())
                self.assertEqual(receipt["request_id"], request_id)
                self.assertEqual(receipt["state"], expected)
                self.assertFalse((run / "control-request").exists())

    def test_execution_marker_exposure_is_rejected(self):
        def leaking_fetch(base, path, timeout):
            if path.startswith("/api/v1/paper-markers/"):
                return (200, json.dumps({"available": True, "enabled": True,
                                         "markers": [{"side": "BUY", "price": 250}]}).encode(), "application/json")
            return self.fake_fetch(base, path, timeout)
        with patch.object(probe, "fetch", side_effect=leaking_fetch):
            checks = probe.inspect("https://test.example/qnext", 1, public_markers=False)
        self.assertTrue(any(x["check"] == "no public paper executions" and x["result"] == "FAIL"
                            for x in checks))


if __name__ == "__main__":
    unittest.main()
