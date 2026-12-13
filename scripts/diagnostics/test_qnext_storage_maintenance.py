import datetime as dt
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import qnext_storage_maintenance as maintenance


class MaintenanceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / "config").mkdir()
        (self.root / "run").mkdir()
        (self.root / "run/desired-state").write_text("stopped")
        (self.root / "storage/research/options/1s/2026/10").mkdir(parents=True)
        self.now = dt.datetime(2026, 12, 8, 16, tzinfo=dt.timezone.utc)
        self.helpers = maintenance.archive_helpers()

    def certify_candles(self, source, interval="1s"):
        import hashlib
        directory = self.root / "config/research-candle-certificates"
        directory.mkdir(exist_ok=True)
        payload = source.read_bytes()
        receipt = {"schema": "QNEXT.RESEARCH.CANDLE_CERTIFICATE/1", "day": source.stem,
                   "interval": interval, "source_sha256": hashlib.sha256(payload).hexdigest(),
                   "source_bytes": len(payload), "historical_scope_verified": True,
                   "volume_authority_verified": True, "recovery_dependencies_verified": True,
                   "instruments": {"QNEXT:NIFTY-SYN": {"1s": "VERIFIED", "5s": "VERIFIED", "1m": "VERIFIED"},
                                   "QNEXT:NIFTY-SYN+": {"1s": "VERIFIED", "5s": "VERIFIED", "1m": "VERIFIED"}}}
        path = directory / (source.stem + "-" + interval + ".json")
        path.write_text(json.dumps(receipt))
        return path

    def test_policy_defaults_and_invalid_values(self):
        self.assertIsNone(maintenance.policy(self.root)["raw_days"])
        self.assertFalse(maintenance.policy(self.root)["archive_enabled"])
        self.assertEqual(maintenance.research_pass(self.root, maintenance.policy(self.root), self.now, self.helpers)["state"], "DISABLED")
        path = self.root / "config/storage-policy.json"
        for data in ({"raw_days": True}, {"archive_after_days": 1}, {"option_sampling": "5s"},
                     {"warning_percent": 90, "critical_percent": 80}, {"unexpected": 1}):
            path.write_text(json.dumps(data))
            with self.assertRaises(ValueError):
                maintenance.policy(self.root)
        path.write_text(json.dumps({"raw_days": 7, "option_sampling": "15s"}))
        self.assertEqual(maintenance.policy(self.root)["raw_days"], 7)
        path.write_text(json.dumps({"raw_days": 7, "option_sampling": "off"}))
        self.assertEqual(maintenance.policy(self.root)["option_sampling"], "off")

    def test_one_staged_archive_and_protected_synthetic(self):
        lane = self.root / "storage/research/options/1s/2026/10"
        for day in ("01", "02"):
            source = lane / ("2026-10-" + day + ".jsonl")
            source.write_bytes(b'{"sample":123}\n' * 1000)
            os.utime(source, (self.now.timestamp()-172800,)*2)
        synthetic = self.root / "storage/research/synthetic/1s/2026/10/2026-10-01.jsonl"
        synthetic.parent.mkdir(parents=True)
        synthetic.write_text("protected")
        p = {**maintenance.DEFAULT, "archive_enabled": True}
        with patch.object(maintenance, "MIN_FREE", 0):
            first = maintenance.research_pass(self.root, p, self.now, self.helpers)
            self.assertEqual(first["state"], "ARCHIVED_ORIGINAL_RETAINED")
            self.assertEqual(first["reclaimed_bytes"], 0)
            self.assertEqual(maintenance.research_pass(self.root, p, self.now, self.helpers)["state"], "AWAITING_RETIREMENT")
        self.assertTrue((lane / "2026-10-01.jsonl").exists())
        self.assertTrue(synthetic.exists())
        self.assertEqual(len(list((self.root / "storage/research-archive").rglob("*.gz"))), 1)

    def test_automatic_retirement_requires_verified_backup(self):
        lane = self.root / "storage/research/options/1s/2026/10"
        source = lane / "2026-10-01.jsonl"
        source.write_bytes(b'{"sample":123}\n' * 10000)
        os.utime(source, (self.now.timestamp()-172800,)*2)
        p = {**maintenance.DEFAULT, "archive_enabled": True, "research_auto_retire": True}
        with patch.object(maintenance, "MIN_FREE", 0):
            report = maintenance.research_pass(self.root, {**p, "research_auto_retire": False}, self.now, self.helpers)
        self.assertEqual(report["state"], "ARCHIVED_ORIGINAL_RETAINED")
        self.assertEqual(maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)["state"],
                         "CANDLE_CERTIFICATION_REQUIRED")
        self.assertTrue(source.exists())
        # A same-filesystem folder must not be accepted as an independent backup.
        backup_root = self.root / "backup"
        backup_root.mkdir()
        (self.root / "config/research-backup-root").write_text(str(backup_root))
        with self.assertRaises(ValueError):
            maintenance.backup_verified_archive(self.root, "1s", "2026-10-01",
                self.helpers["paths"](self.root, "1s", "2026-10-01")[1], self.helpers)
        # Mock only mount selection for the unit test, not the checksum gates.
        backup = backup_root / "2026-10-01.jsonl.gz"
        with patch.object(maintenance, "research_backup_path", return_value=backup):
            report = maintenance.research_pass(self.root, p, self.now, self.helpers)
            self.assertEqual(report["state"], "BACKED_UP_AWAITING_OFFLINE")
            self.assertTrue(source.exists())
            report = maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)
            self.assertEqual(report["state"], "CANDLE_CERTIFICATION_REQUIRED")
            self.assertTrue(source.exists())
            receipt = self.certify_candles(source)
            data = json.loads(receipt.read_text())
            data["instruments"]["QNEXT:NIFTY-SYN"]["1s"] = "MISSING"
            receipt.write_text(json.dumps(data))
            self.assertEqual(maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)["state"], "CANDLE_CERTIFICATION_REQUIRED")
            self.assertTrue(source.exists())
            self.certify_candles(source)
            report = maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)
            self.assertEqual(report["state"], "RETIRED_WITH_VERIFIED_BACKUP")
        self.assertFalse(source.exists())
        self.assertTrue(backup.exists())

    def test_uncertified_staged_day_does_not_block_verified_day(self):
        lane = self.root / "storage/research/options/1s/2026/10"
        sources = [lane / ("2026-10-" + day + ".jsonl") for day in ("01", "02")]
        backup = self.root / "backup"
        backup.mkdir()
        p = {**maintenance.DEFAULT, "archive_enabled": True, "research_auto_retire": True}
        for source in sources:
            source.write_bytes(b'{"sample":123}\n' * 10000)
            os.utime(source, (self.now.timestamp()-172800,)*2)
            self.helpers["operation"](self.root, "1s", source.stem, "archive", now=self.now)
        self.certify_candles(sources[1])
        with patch.object(maintenance, "research_backup_path",
                          side_effect=lambda root, interval, day, helpers: backup / (day + ".gz")):
            for source in sources:
                archive = self.helpers["paths"](self.root, "1s", source.stem)[1]
                maintenance.backup_verified_archive(self.root, "1s", source.stem, archive, self.helpers)
            report = maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)
        self.assertEqual(report["state"], "RETIRED_WITH_VERIFIED_BACKUP")
        self.assertEqual(report["day"], sources[1].stem)
        self.assertEqual(report["blocked_days_skipped"], 1)
        self.assertTrue(sources[0].exists())
        self.assertFalse(sources[1].exists())

    def test_certified_staged_day_prioritized_for_backup(self):
        lane = self.root / "storage/research/options/1s/2026/10"
        sources = [lane / ("2026-10-" + day + ".jsonl") for day in ("01", "02")]
        p = {**maintenance.DEFAULT, "research_auto_retire": True}
        for source in sources:
            source.write_bytes(b'{"sample":123}\\n' * 10000)
            os.utime(source, (self.now.timestamp()-172800,)*2)
            self.helpers["operation"](self.root, "1s", source.stem, "archive", now=self.now)
        self.certify_candles(sources[1])
        with patch.object(maintenance, "backup_verified_archive") as backup, patch.object(maintenance, "research_backup_path", return_value=self.root / "backup.gz"):
            report = maintenance.research_pass(self.root, p, self.now, self.helpers)
        self.assertEqual(report["day"], sources[1].stem)
        self.assertEqual(backup.call_args.args[2], sources[1].stem)
        self.assertTrue(all(source.exists() for source in sources))

    def test_direct_external_backup_progress_and_restore(self):
        lane = self.root / "storage/research/options/1s/2026/10"
        sources = [lane / ("2026-10-" + day + ".jsonl") for day in ("01", "02")]
        for source in sources:
            source.write_bytes(b'{"sample":123}\n' * 10000)
            os.utime(source, (self.now.timestamp()-172800,)*2)
        payload = sources[1].read_bytes()
        backup_dir = self.root / "backup"
        backup_dir.mkdir()
        p = {**maintenance.DEFAULT, "research_auto_retire": True}
        with patch.object(maintenance, "research_backup_path",
                          side_effect=lambda root, interval, day, helpers: backup_dir / (day + ".gz")):
            first = maintenance.research_pass(self.root, p, self.now, self.helpers)
            second = maintenance.research_pass(self.root, p, self.now, self.helpers)
            self.assertEqual(first["day"], sources[0].stem)
            self.assertEqual(second["day"], sources[1].stem)
            self.assertTrue(first["external_only"] and second["external_only"])
            self.assertFalse((self.root / "storage/research-archive").exists())
            self.assertTrue(all(source.exists() for source in sources))
            self.assertEqual(maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)["state"],
                             "CANDLE_CERTIFICATION_REQUIRED")
            self.certify_candles(sources[1])
            report = maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers)
            self.assertEqual(report["state"], "RETIRED_WITH_VERIFIED_BACKUP")
            self.assertGreater(report["reclaimed_bytes"], 0)
            self.assertTrue(sources[0].exists())
            self.assertFalse(sources[1].exists())
            self.helpers["operation"](self.root, "1s", sources[1].stem, "restore", confirmed=True,
                                      option_backup=backup_dir / (sources[1].stem + ".gz"))
            self.assertEqual(sources[1].read_bytes(), payload)

    def test_dashboard_verify_then_local_cleanup(self):
        lane = self.root / "storage/research/options/1s/2026/10"
        source = lane / "2026-10-01.jsonl"
        data = {"schema": "QNEXT.RESEARCH.OPTION_SNAPSHOT/1", "interval": "1s",
                "underlying_key": "NSE_INDEX|Nifty 50"}
        payload = (json.dumps(data) + "\n").encode() * 10000
        source.write_bytes(payload)
        os.utime(source, (self.now.timestamp()-172800,)*2)
        p = {**maintenance.DEFAULT, "chart_cleanup": "verify", "chart_cleanup_run": "1800000000000",
             "option_sampling": "off", "raw_capture": "off"}
        with patch.object(maintenance, "audit_research_day", return_value={"state": "CANDLE_PARITY_PASSED"}) as audit:
            maintenance.chart_cleanup(self.root, p, self.now, self.root / "binary", self.helpers)
            self.assertTrue(source.exists())
            report = json.loads((self.root / "run/chart-cleanup.json").read_text())
            self.assertEqual(report["verified"], 1)
            self.assertEqual(report["state"], "COMPLETE")
            self.assertEqual(audit.call_args.args[3], ["QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+"])
            p["chart_cleanup"] = "local"
            with patch.object(maintenance, "policy", return_value=p), patch.object(maintenance, "off_session", return_value=True):
                maintenance.chart_cleanup(self.root, p, self.now, self.root / "binary", self.helpers)
            self.assertFalse(source.exists())
            report = json.loads((self.root / "run/chart-cleanup.json").read_text())
            self.assertGreater(report["reclaimed_bytes"], 0)
            self.helpers["operation"](self.root, "1s", source.stem, "restore", confirmed=True)
            self.assertEqual(source.read_bytes(), payload)

    def test_dashboard_holds_unknown_scope_and_missing_candles(self):
        source = self.root / "storage/research/options/1s/2026/10/2026-10-01.jsonl"
        source.write_text('{"schema":"unknown"}\n')
        os.utime(source, (self.now.timestamp()-172800,)*2)
        p = {**maintenance.DEFAULT, "chart_cleanup": "verify", "chart_cleanup_run": "1800000000000",
             "option_sampling": "off", "raw_capture": "off"}
        maintenance.chart_cleanup(self.root, p, self.now, self.root / "binary", self.helpers)
        report = json.loads((self.root / "run/chart-cleanup.json").read_text())
        self.assertEqual(report["held"], 1)
        self.assertEqual(report["state"], "COMPLETE_WITH_HELD")
        self.assertTrue(source.exists())
        source.write_text('{"schema":"QNEXT.RESEARCH.OPTION_SNAPSHOT/1","interval":"1s","underlying_key":"NSE_INDEX|Nifty 50"}\n')
        os.utime(source, (self.now.timestamp()-172800,)*2)
        p["chart_cleanup_run"] = "1800000000001"
        with patch.object(maintenance, "audit_research_day", return_value={"state": "CANDLE_PARITY_BLOCKED"}):
            maintenance.chart_cleanup(self.root, p, self.now, self.root / "binary", self.helpers)
        report = json.loads((self.root / "run/chart-cleanup.json").read_text())
        self.assertEqual(report["held"], 1)
        self.assertEqual(report["state"], "COMPLETE_WITH_HELD")
        self.assertTrue(source.exists())

    def test_readonly_research_preflight_pass_and_missing_lane(self):
        source = self.root / "storage/research/options/1s/2026/10/2026-10-01.jsonl"
        source.write_bytes(b'{"sample":123}\\n' * 100)
        os.utime(source, (self.now.timestamp()-172800,)*2)
        binary = self.root / "market-core"
        binary.touch()
        instrument = "QNEXT:NIFTY-SYN+"
        audit = {"instrument_id": instrument, "utc_day": source.stem,
                 "lanes": [{"timeframe": tf, "complete_regular_window": True,
                            "expected_regular_buckets": n, "present": n, "missing": 0,
                            "invalid": 0, "degraded_quality": 0}
                           for tf, n in (("1s", 22500), ("5s", 4500), ("1m", 375))],
                 "pairs": [{"source": src, "target": dst, "checked": True,
                            "compared": n, "mismatched": 0}
                           for src, dst, n in (("1s", "5s", 4500), ("5s", "1m", 375))]}
        with patch.object(maintenance.subprocess, "run") as run:
            run.return_value.stdout = json.dumps(audit).encode()
            result = maintenance.audit_research_day(self.root, "1s", source.stem, [instrument],
                                                     binary, self.helpers, self.now)
            self.assertEqual(result["state"], "CANDLE_PARITY_PASSED")
            self.assertFalse(result["deletion_authorized"])
            audit["lanes"][0]["missing"] = 1
            run.return_value.stdout = json.dumps(audit).encode()
            result = maintenance.audit_research_day(self.root, "1s", source.stem, [instrument],
                                                     binary, self.helpers, self.now)
            self.assertEqual(result["state"], "CANDLE_PARITY_BLOCKED")
        self.assertTrue(source.exists())
        self.assertFalse((self.root / "config/research-candle-certificates").exists())

    def test_post_close_requires_certified_calendar_and_active_off(self):
        p = {**maintenance.DEFAULT, "research_auto_retire": True, "option_sampling": "off"}
        marker = self.root / "config/research-post-close-certified"
        self.assertFalse(maintenance.post_close_retirement_ready(self.root, p, self.now, self.helpers))
        marker.write_bytes(maintenance.POST_CLOSE_CERTIFICATE + b"\n")
        local_day = self.now.astimezone(dt.timezone(dt.timedelta(hours=5, minutes=30))).date().isoformat()
        feed = {"option_recording": "off", "telemetry": {"system_flow": {"market_session": {
            "date_ist": local_day, "cash_phase": "OUTSIDE_SESSION", "certified_until": "2027-01-01"}}}}
        with patch.object(maintenance.http.client, "HTTPConnection") as connection:
            response = connection.return_value.getresponse.return_value
            response.status = 200
            response.read.return_value = json.dumps(feed).encode()
            self.assertTrue(maintenance.post_close_retirement_ready(self.root, p, self.now, self.helpers))
            feed["option_recording"] = "15s"
            response.read.return_value = json.dumps(feed).encode()
            self.assertFalse(maintenance.post_close_retirement_ready(self.root, p, self.now, self.helpers))
            feed["option_recording"] = "off"
            feed["telemetry"]["system_flow"]["market_session"]["cash_phase"] = "CALENDAR_UNVERIFIED"
            response.read.return_value = json.dumps(feed).encode()
            self.assertFalse(maintenance.post_close_retirement_ready(self.root, p, self.now, self.helpers))
            self.assertFalse(maintenance.post_close_retirement_ready(self.root, {**p, "option_sampling": "15s"}, self.now, self.helpers))

    def test_post_close_retirement_preserves_original_when_guard_fails(self):
        source = self.root / "storage/research/options/1s/2026/10/2026-10-01.jsonl"
        source.write_bytes(b'{"sample":123}\n' * 10000)
        os.utime(source, (self.now.timestamp()-172800,)*2)
        p = {**maintenance.DEFAULT, "research_auto_retire": True, "option_sampling": "off"}
        with patch.object(maintenance, "MIN_FREE", 0):
            maintenance.research_pass(self.root, {**p, "research_auto_retire": False}, self.now, self.helpers)
        backup = self.root / "backup.gz"
        with patch.object(maintenance, "research_backup_path", return_value=backup):
            maintenance.research_pass(self.root, p, self.now, self.helpers)
            with patch.object(maintenance, "post_close_retirement_ready", return_value=True):
                self.assertEqual(maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers, post_close=True)["state"], "CANDLE_CERTIFICATION_REQUIRED")
            self.certify_candles(source)
            with patch.object(maintenance, "post_close_retirement_ready", side_effect=[True, True, False]):
                with self.assertRaises(ValueError):
                    maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers, post_close=True)
            self.assertTrue(source.exists())
            with patch.object(maintenance, "post_close_retirement_ready", return_value=True):
                result = maintenance.retire_backed_up_research(self.root, p, self.now, self.helpers, post_close=True)
            self.assertEqual(result["state"], "RETIRED_WITH_VERIFIED_BACKUP")
            self.assertTrue(result["post_close"])
            self.assertFalse(source.exists())

    def test_closed_log_compression(self):
        log = self.root / "logs/rotated"
        log.mkdir(parents=True)
        path = log / ("data-collector.log.20261001T000000Z." + "a"*32 + ".closed")
        path.write_bytes(b"repeated log line\n" * 10000)
        os.utime(path, (self.now.timestamp()-172800,)*2)
        active = log.parent / "data-collector.log"
        active.write_text("live")
        p = {**maintenance.DEFAULT, "log_rotation_enabled": True}
        with patch.object(maintenance, "MIN_FREE", 0):
            report = maintenance.log_pass(self.root, p, self.now, self.helpers)
        self.assertEqual(report["state"], "COMPRESSED")
        self.assertFalse(path.exists())
        self.assertTrue(path.with_name(path.name + ".gz").exists())
        self.assertEqual(active.read_text(), "live")

    def test_off_session_guard(self):
        now = dt.datetime(2026, 12, 8, 5, tzinfo=dt.timezone.utc)
        self.assertFalse(maintenance.off_session(now))
        self.assertEqual(maintenance.research_pass(self.root, {**maintenance.DEFAULT, "archive_enabled": True}, now, self.helpers)["state"], "MARKET_WINDOW")


if __name__ == "__main__":
    unittest.main()
