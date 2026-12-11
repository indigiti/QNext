import datetime as dt
import json
import os
from pathlib import Path
import tempfile
import unittest

from qnext_storage_inventory import inventory, refresh_cache


class StorageInventoryTests(unittest.TestCase):
    def test_full_root_and_raw_preview(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            now = dt.datetime(2026, 12, 8, tzinfo=dt.timezone.utc)

            def put(relative, size, age=60):
                path = root / relative
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"x" * size)
                stamp = now.timestamp() - age * 86400
                os.utime(path, (stamp, stamp))
                return path

            old = put("storage/raw/upstox/2026/10/2026-10-01.jsonl", 4096)
            put("storage/raw/upstox/2026/12/2026-12-07.jsonl", 12)
            put("storage/raw/upstox/2026/10/2026-10-02.jsonl", 17, age=0)
            put("storage/raw/upstox/2026/11/2026-10-03.jsonl", 19)
            put("storage/market/NIFTY/5s/2026-10-01.jsonl", 21)
            put("storage-quarantine/market/NIFTY/old.jsonl", 23)
            put("releases/abc/file", 25)
            put("ml-dependencies/versions/abc/wheel.whl", 27)
            put("logs/core.log", 29)
            (root / "external-link").symlink_to("/etc", target_is_directory=True)
            report = inventory(root, now=now)
            self.assertTrue(report["complete"])
            self.assertEqual(report["total"]["files"], 9)
            self.assertEqual(report["expired_raw_preview"]["files"], 1)
            self.assertEqual(report["expired_raw_preview"]["apparent_bytes"], 4096)
            self.assertEqual(report["expired_raw_preview"]["allocated_bytes"],
                             old.stat().st_blocks * 512)
            self.assertEqual(report["skipped_symlinks"], 1)
            self.assertEqual(set(dict(report["categories"])),
                             {"storage", "storage-quarantine", "releases", "ml-dependencies", "logs"})
            self.assertEqual(dict(report["market_timeframes"])["5s"]["files"], 1)
            self.assertTrue(old.exists())
            self.assertEqual(report["total"]["allocated_bytes"],
                             sum(row["allocated_bytes"] for _, row in report["categories"]))

    def test_research_dataset_breakdown(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for relative in ("options/1s", "options/15s", "synthetic/1s"):
                path = root / "storage/research" / relative / "2026/12/2026-12-07.jsonl"
                path.parent.mkdir(parents=True)
                path.write_bytes(b"{}\n")
            report = inventory(root)
            groups = dict(report["research_datasets"])
            self.assertEqual(set(groups), {"options/1s", "options/15s", "synthetic/1s"})
            self.assertTrue(all(row["files"] == 1 for row in groups.values()))
            self.assertEqual(sum(row["allocated_bytes"] for row in groups.values()),
                             sum(p.stat().st_blocks * 512 for p in (root / "storage/research").rglob("*.jsonl")))

    def test_date_inventory_counts_blocks_without_authorizing_expiry(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            now = dt.datetime(2026, 12, 12, tzinfo=dt.timezone.utc)
            paths = {
                "core": "market/NIFTY/1s/2026/11/2026-11-12.jsonl.gz",
                "derived": "market/NIFTY/15s/2026/11/2026-11-12.jsonl",
                "raw": "raw/upstox/2026/11/2026-11-12.jsonl",
                "options": "research/options/15s/2026/11/2026-11-12.jsonl",
                "recovery": "research/synthetic/1s/2026/11/2026-11-12.jsonl",
                "archive": "research-archive/options/15s/2026/11/2026-11-12.jsonl.gz",
            }
            expected = {}
            for kind, relative in paths.items():
                path = root / "storage" / relative
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"x" * 4096)
                expected[kind] = path.stat().st_blocks * 512
            invalid = root / "storage/market/NIFTY/1s/2026/12/2026-11-12.jsonl"
            invalid.parent.mkdir(parents=True)
            invalid.write_bytes(b"invalid")
            report = inventory(root, now=now)
            self.assertEqual(report["candle_cutoff_30d_utc"], "2026-11-13")
            self.assertEqual(dict(report["dated_market_data"]), {"2026-11-12": expected})
            self.assertEqual(report["undated_storage_allocated_bytes"], invalid.stat().st_blocks * 512)
            self.assertFalse(report["dated_market_data_truncated"])
            self.assertTrue(all((root / "storage" / name).exists() for name in paths.values()))

    def test_atomic_cache_and_refresh_interval(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "run").mkdir()
            path = root / "run/storage-inventory.json"
            self.assertEqual(refresh_cache(root), 0)
            report = json.loads(path.read_text())
            self.assertTrue(report["complete"])
            self.assertEqual(report["market_timeframes"], [])
            (root / "new-data").write_bytes(b"new")
            self.assertEqual(refresh_cache(root), 0)
            self.assertEqual(json.loads(path.read_text()), report)
            self.assertEqual(list((root / "run").glob(".storage-inventory-*")), [])

    def test_hardlinks_and_invalid_inputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "file").write_bytes(b"payload")
            os.link(root / "file", root / "duplicate")
            report = inventory(root)
            self.assertEqual(report["total"]["files"], 1)
            with self.assertRaises(ValueError):
                inventory(root, keep_days=0)
            with self.assertRaises(ValueError):
                inventory(Path("/"))
            (root / "link").symlink_to(root, target_is_directory=True)
            with self.assertRaises(ValueError):
                inventory(root / "link")


if __name__ == "__main__":
    unittest.main()
