import datetime as dt
import gzip
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import qnext_candle_retirement as retirement


class CandleRetirementTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / "run").mkdir()
        (self.root / "config").mkdir()
        (self.root / "run/desired-state").write_text("stopped")
        self.source = self.root / "storage/market/NSE_NIFTY50/5m/2026/10/2026-10-01.jsonl"
        self.source.parent.mkdir(parents=True)
        self.raw = b'{"instrument_id":"NSE:NIFTY50","timeframe":"5m","fixture":123}\n' * 500
        self.source.write_bytes(self.raw)
        self.now = dt.datetime(2026, 12, 8, 16, tzinfo=dt.timezone.utc)
        os.utime(self.source, (self.now.timestamp()-172800,)*2)
        self.h = retirement.helpers()
        self.audit = {"retire_eligible": True, "bars_sha256": "a"*64, "canonical_exact": False}

    def test_parity_and_backup_gate_then_restore_with_overlay(self):
        with patch.object(retirement, "certify", return_value={"retire_eligible": False}):
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
        self.assertEqual(report["state"], "PARITY_NOT_CERTIFIED")
        self.assertTrue(self.source.exists())
        with patch.object(retirement, "certify", return_value=self.audit):
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
            self.assertEqual(report["state"], "PARITY_CERTIFIED_AWAITING_BACKUP_GATE")
            (self.root / "config/candle-retirement-enabled").write_text(retirement.CONFIRM)
            same_volume = self.root / "backup"
            same_volume.mkdir()
            (self.root / "config/candle-backup-root").write_text(str(same_volume))
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
            self.assertEqual(report["state"], "AUDIT_FAILED")
            self.assertTrue(self.source.exists())
            archive = same_volume / "2026-10-01.jsonl.gz"
            with patch.object(retirement, "backup_path", return_value=archive):
                report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
                self.assertEqual(report["state"], "RETIRED_WITH_VERIFIED_BACKUP")
                self.assertGreater(report["reclaimed_bytes"], 0)
                self.assertEqual(gzip.decompress(archive.read_bytes()), self.raw)
                self.assertFalse(self.source.exists())
                reference = Path(str(self.source) + ".ref")
                self.assertTrue(reference.exists())
                self.assertEqual(json.loads(reference.read_text())["bars_sha256"], "a"*64)
                overlay = b'{"correction":1}\n'
                self.source.write_bytes(overlay)
                restored = retirement.restore_day(self.root, str(self.source.relative_to(self.root)), self.h)
                self.assertEqual(restored["state"], "RESTORED")
                self.assertEqual(self.source.read_bytes(), self.raw + overlay)
                self.assertFalse(reference.exists())
                self.assertTrue(archive.exists())

    def test_one_second_requires_separate_gate_and_age(self):
        source = self.root / "storage/market/NSE_NIFTY50/1s/2026/10/2026-10-01.jsonl"
        source.parent.mkdir(parents=True)
        source.write_bytes(self.raw.replace(b'"5m"', b'"1s"'))
        os.utime(source, (self.now.timestamp()-172800,)*2)
        self.assertNotIn(source, [row[1] for row in retirement.candidates(self.root, self.now, self.h)])
        (self.root / "config/candle-1s-retirement-enabled").write_text(retirement.ONE_SECOND_CONFIRM)
        self.assertIn(source, [row[1] for row in retirement.candidates(self.root, self.now, self.h)])
        (self.root / "config/candle-1s-retention-days").write_text("90")
        self.assertNotIn(source, [row[1] for row in retirement.candidates(self.root, self.now, self.h)])
        (self.root / "config/candle-1s-retention-days").write_text("30")
        self.source.unlink()
        with patch.object(retirement, "certify", return_value=self.audit):
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
        self.assertEqual(report["state"], "PARITY_CERTIFIED_AWAITING_BACKUP_GATE")
        self.assertTrue(source.exists())
        (self.root / "config/candle-retirement-enabled").write_text(retirement.CONFIRM)
        with patch.object(retirement, "certify", return_value={**self.audit, "canonical_exact": True}):
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
        self.assertEqual(report["state"], "1S_ARCHIVE_GATE_BLOCKED")
        self.assertTrue(source.exists())

    def test_kept_day_and_running_runtime_are_protected(self):
        (self.root / "config/storage-kept-days.json").write_text(json.dumps({
            "schema": "QNEXT.STORAGE.KEEP/1", "kept": [{"symbol": "NSE_NIFTY50", "date": "2026-10-01"}]
        }))
        self.assertEqual(retirement.candidates(self.root, self.now, self.h), [])
        (self.root / "run/desired-state").write_text("running")
        with self.assertRaises(ValueError):
            retirement.sweep(self.root, "fixture", self.now, "", self.h)
        self.assertTrue(self.source.exists())


if __name__ == "__main__":
    unittest.main()
