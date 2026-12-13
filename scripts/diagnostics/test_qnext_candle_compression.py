import datetime as dt
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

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

    def test_managed_online_compression_is_cold_lossless_and_preserves_overlays(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "config").mkdir()
            (root / "run").mkdir()
            (root / "config/canonical-candles-permanent").write_text("PERMANENT CANONICAL HISTORY/1\n")
            now = dt.datetime(2026, 12, 8, 16, tzinfo=dt.timezone.utc)
            source = root / "storage/market/NSE_NIFTY50/5m/2026/10/2026-10-01.jsonl"
            source.parent.mkdir(parents=True)
            raw = b'{"fixture":123}\n' * 10000
            source.write_bytes(raw)
            recent = root / "storage/market/NSE_NIFTY50/5m/2026/11/2026-11-30.jsonl"
            recent.parent.mkdir(parents=True)
            recent.write_bytes(raw)
            for path in (source, recent):
                os.utime(path, (now.timestamp()-172800,)*2)
            h = compression.helpers()
            locks = compression.retention_helpers()
            calls = []
            locks["online_history_guard"] = lambda root, h: calls.append("verified")
            with patch.object(compression, "retention_helpers", return_value=locks):
                report = compression.sweep(root, now, h, managed=True, online=True)
                self.assertEqual(report["state"], "COMPRESSED")
                self.assertGreater(report["reclaimed_bytes"], 0)
                self.assertGreaterEqual(len(calls), 3)
                import gzip
                archive = source.with_name(source.name + ".gz")
                self.assertEqual(gzip.decompress(archive.read_bytes()), raw)
                self.assertFalse(source.exists())
                self.assertEqual(recent.read_bytes(), raw)
                source.write_bytes(b"later correction overlay")
                os.utime(source, (now.timestamp()-172800,)*2)
                report = compression.sweep(root, now, h, managed=True, online=True)
                self.assertEqual(report["state"], "CORRECTION_OVERLAY_RETAINED")
                self.assertEqual(source.read_bytes(), b"later correction overlay")
                source.write_bytes(raw)
                os.utime(source, (now.timestamp()-172800,)*2)
                report = compression.sweep(root, now, h, managed=True, online=True)
                self.assertEqual(report["state"], "COMPRESSED")
                self.assertFalse(source.exists())
                (root / "config/candle-compression-disabled").touch()
                self.assertEqual(compression.sweep(root, now, h, managed=True, online=True)["state"],
                                 "READER_CERTIFICATION_REQUIRED")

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
