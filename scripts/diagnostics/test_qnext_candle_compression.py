import datetime as dt
import os
from pathlib import Path
import tempfile
import unittest

import qnext_candle_compression as compression


class CandleCompressionTests(unittest.TestCase):
    def test_certified_offline_compression_and_overlay_protection(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "config").mkdir()
            (root / "run").mkdir()
            (root / "run/desired-state").write_text("stopped")
            source = root / "storage/market/NSE_NIFTY50/5s/2026/10/2026-10-01.jsonl"
            source.parent.mkdir(parents=True)
            raw = b'{"fixture":123}\n' * 10000
            source.write_bytes(raw)
            now = dt.datetime(2026, 12, 8, 16, tzinfo=dt.timezone.utc)
            os.utime(source, (now.timestamp()-172800,)*2)
            h = compression.helpers()
            self.assertEqual(compression.sweep(root, now, h)["state"], "READER_CERTIFICATION_REQUIRED")
            self.assertTrue(source.exists())
            (root / "config/candle-compression-enabled").write_text(compression.CONFIRM)
            (root / "run/desired-state").write_text("running")
            with self.assertRaises(ValueError):
                compression.sweep(root, now, h)
            (root / "run/desired-state").write_text("stopped")
            report = compression.sweep(root, now, h)
            self.assertEqual(report["state"], "COMPRESSED")
            self.assertGreater(report["reclaimed_bytes"], 0)
            self.assertFalse(source.exists())
            archive = source.with_name(source.name + ".gz")
            import gzip
            self.assertEqual(gzip.decompress(archive.read_bytes()), raw)
            source.write_bytes(b"later repair")
            os.utime(source, (now.timestamp()-172800,)*2)
            self.assertEqual(compression.sweep(root, now, h)["state"], "NO_ELIGIBLE_DATA")
            self.assertEqual(source.read_bytes(), b"later repair")

    def test_scope_is_only_canonical_days(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            now = dt.datetime(2026, 12, 8, 16, tzinfo=dt.timezone.utc)
            for tf in ("15s", "5m", "1D"):
                source = root / "storage/market/NSE_NIFTY50" / tf / "2026/10/2026-10-01.jsonl"
                source.parent.mkdir(parents=True)
                source.write_bytes(b"protected")
                os.utime(source, (now.timestamp()-172800,)*2)
            self.assertEqual(compression.eligible_days(root, now, compression.helpers()), [])

    def test_one_second_requires_independent_certification(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "config").mkdir()
            (root / "run").mkdir()
            (root / "run/desired-state").write_text("stopped")
            source = root / "storage/market/NSE_NIFTY50/1s/2026/10/2026-10-01.jsonl"
            source.parent.mkdir(parents=True)
            raw = b'{"fixture":123}\n' * 10000
            source.write_bytes(raw)
            now = dt.datetime(2026, 12, 8, 16, tzinfo=dt.timezone.utc)
            os.utime(source, (now.timestamp()-172800,)*2)
            h = compression.helpers()
            (root / "config/candle-compression-enabled").write_text(compression.CONFIRM)
            self.assertEqual(compression.sweep(root, now, h)["state"], "NO_ELIGIBLE_DATA")
            (root / "config/candle-1s-compression-enabled").write_text(compression.ONE_SECOND_CONFIRM)
            ref = source.with_name(source.name + ".ref")
            ref.write_text("protected reference")
            self.assertEqual(compression.sweep(root, now, h)["state"], "NO_ELIGIBLE_DATA")
            ref.unlink()
            report = compression.sweep(root, now, h)
            self.assertEqual(report["state"], "COMPRESSED")
            self.assertGreater(report["reclaimed_bytes"], 0)
            import gzip
            self.assertEqual(gzip.decompress(source.with_name(source.name + ".gz").read_bytes()), raw)
            self.assertFalse(source.exists())



if __name__ == "__main__":
    unittest.main()
