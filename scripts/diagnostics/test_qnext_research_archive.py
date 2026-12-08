import datetime as dt
import os
from pathlib import Path
import tempfile
import unittest

from qnext_research_archive import check_offline, manifest_path, operation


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
