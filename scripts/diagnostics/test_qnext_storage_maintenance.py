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

    def test_policy_defaults_and_invalid_values(self):
        self.assertIsNone(maintenance.policy(self.root)["raw_days"])
        path = self.root / "config/storage-policy.json"
        for data in ({"raw_days": True}, {"archive_after_days": 1}, {"option_sampling": "5s"},
                     {"warning_percent": 90, "critical_percent": 80}, {"unexpected": 1}):
            path.write_text(json.dumps(data))
            with self.assertRaises(ValueError):
                maintenance.policy(self.root)
        path.write_text(json.dumps({"raw_days": 7, "option_sampling": "15s"}))
        self.assertEqual(maintenance.policy(self.root)["raw_days"], 7)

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
