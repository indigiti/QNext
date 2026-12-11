import datetime as dt
import json
import hashlib
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from qnext_research_archive import check_offline, manifest_path, operation, raw_paths


class ResearchArchiveTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.day = "2026-10-01"
        self.now = dt.datetime(2026, 12, 8, tzinfo=dt.timezone.utc)
        self.source = self.root / "storage/research/options/1s/2026/10/2026-10-01.jsonl"
        self.source.parent.mkdir(parents=True)
        self.payload = b'{"schema":"test","snapshot":123}\n' * 10000
        self.source.write_bytes(self.payload)
        os.utime(self.source, (self.now.timestamp()-172800,)*2)
        self.archive = self.root / "storage/research-archive/options/1s/2026/10/2026-10-01.jsonl.gz"

    def run_action(self, action, confirmed=False):
        return operation(self.root, "1s", self.day, action, confirmed, self.now)

    def test_archive_verify_retire_restore(self):
        self.assertEqual(self.run_action("plan")["source_bytes"], len(self.payload))
        result = self.run_action("archive")
        self.assertGreater(result["potential_savings_bytes"], 0)
        self.assertEqual(self.source.read_bytes(), self.payload)
        self.assertEqual(self.run_action("verify")["sha256"], result["sha256"])
        with self.assertRaises(FileExistsError):
            self.run_action("archive")
        with self.assertRaises(ValueError):
            self.run_action("retire")
        self.run_action("retire", True)
        self.assertFalse(self.source.exists())
        self.run_action("restore", True)
        self.assertEqual(self.source.read_bytes(), self.payload)
        with self.assertRaises(ValueError):
            self.run_action("restore", True)

    def test_corrupted_archive_never_retires(self):
        self.run_action("archive")
        self.archive.write_bytes(b"corrupt")
        with self.assertRaises((OSError, ValueError, EOFError)):
            self.run_action("retire", True)
        self.assertEqual(self.source.read_bytes(), self.payload)

    def test_checksum_manifest_is_required(self):
        self.run_action("archive")
        manifest_path(self.archive).unlink()
        with self.assertRaises(FileNotFoundError):
            self.run_action("retire", True)
        self.assertTrue(self.source.exists())

    def test_raw_archive_requires_external_backup_and_offline_certificate(self):
        source = self.root / "storage/raw/upstox/2026/10/2026-10-01.jsonl"
        source.parent.mkdir(parents=True)
        source.write_bytes(self.payload)
        os.utime(source, (self.now.timestamp()-172800,)*2)
        config = self.root / "config"
        config.mkdir()
        (config / "raw-backup-root").write_text(str(self.root))
        with self.assertRaises(ValueError):
            raw_paths(self.root, "upstox", self.day, True)
        with self.assertRaises(ValueError):
            raw_paths(self.root, "../unsafe", self.day, True)
        # Isolate archive logic in a fixture; actual raw_paths rejects a
        # same-filesystem destination, tested above.
        archive = self.root / "fixture-backup/raw.jsonl.gz"
        archive.parent.mkdir()
        run = self.root / "run"
        run.mkdir()
        (run / "desired-state").write_text("stopped")
        with patch("qnext_research_archive.raw_paths", return_value=(source, archive, dt.date.fromisoformat(self.day))):
            def action(name, confirmed=False):
                return operation(self.root, "upstox", self.day, name, confirmed, self.now, raw_provider="upstox")
            action("archive")
            self.assertTrue(source.exists())
            action("verify")
            with self.assertRaises(FileNotFoundError):
                action("retire", True)
            marker = config / "raw-retirement-enabled"
            marker.write_text("RAW RESTORE AND OFFLINE DEPENDENCIES VERIFIED")
            with self.assertRaises(ValueError):
                action("retire")
            (run / "desired-state").write_text("running")
            with self.assertRaises(ValueError):
                action("retire", True)
            (run / "desired-state").write_text("stopped")
            with self.assertRaises(ValueError):
                action("retire", True)
            receipts = config / "raw-retirement-certificates/upstox"
            receipts.mkdir(parents=True)
            receipt = receipts / (self.day + ".json")
            data = {"schema": "QNEXT.RAW.RETIREMENT/1", "provider": "upstox",
                    "utc_day": self.day, "sha256": "0" * 64,
                    "source_bytes": len(self.payload), "offline_dependencies_verified": True,
                    "restore_verified": True}
            receipt.write_text(json.dumps(data))
            with self.assertRaises(ValueError):
                action("retire", True)
            self.assertTrue(source.exists())
            data["sha256"] = hashlib.sha256(self.payload).hexdigest()
            receipt.write_text(json.dumps(data))
            action("retire", True)
            self.assertFalse(source.exists())
            action("restore", True)
            self.assertEqual(source.read_bytes(), self.payload)

    def test_offline_checks(self):
        run = self.root / "run"
        run.mkdir()
        desired = run / "desired-state"
        desired.write_text("running")
        with self.assertRaises(ValueError):
            check_offline(run)
        desired.write_text("stopped")
        pid = run / "market-core.pid"
        pid.write_text(str(os.getpid()))
        with self.assertRaises(ValueError):
            check_offline(run)
        pid.unlink()
        check_offline(run)

    def test_source_changes_never_retire(self):
        self.run_action("archive")
        self.source.write_bytes(self.payload + b"new")
        os.utime(self.source, (self.now.timestamp()-172800,)*2)
        with self.assertRaises(ValueError):
            self.run_action("retire", True)
        self.assertTrue(self.source.exists())

    def test_recent_and_unsafe_sources_rejected(self):
        with self.assertRaises(ValueError):
            operation(
                self.root, "1s", self.day, "archive", now=dt.datetime(2026, 10, 2, tzinfo=dt.timezone.utc))
        self.source.unlink()
        self.source.symlink_to("/etc/passwd")
        with self.assertRaises(ValueError):
            self.run_action("archive")
        with self.assertRaises(ValueError):
            operation(self.root, "synthetic", self.day, "archive", now=self.now)


if __name__ == "__main__":
    unittest.main()
