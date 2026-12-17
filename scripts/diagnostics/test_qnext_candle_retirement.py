import datetime as dt
import gzip
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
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

    def test_activate_permanent_history_requires_stopped_runtime_and_is_idempotent(self):
        marker = self.root / "config/canonical-candles-permanent"
        with self.assertRaises(ValueError):
            retirement.activate_permanent_history(self.root, self.h, False)
        desired = self.root / "run/desired-state"
        desired.write_text("running")
        with self.assertRaises(ValueError):
            retirement.activate_permanent_history(self.root, self.h, True)
        desired.write_text("stopped")
        pid = self.root / "run/market-core.pid"
        pid.write_text(str(os.getpid()))
        with self.assertRaises(ValueError):
            retirement.activate_permanent_history(self.root, self.h, True)
        pid.unlink()
        self.assertFalse(marker.exists())
        result = retirement.activate_permanent_history(self.root, self.h, True)
        self.assertEqual(result["state"], "PROTECTED")
        self.assertTrue(result["restart_required"])
        self.assertFalse(result["write_omission"])
        self.assertTrue(retirement.permanent_market_history(self.root))
        self.assertEqual(marker.read_bytes(), b"PERMANENT CANONICAL HISTORY/1\n")
        self.assertEqual(retirement.activate_permanent_history(self.root, self.h, True)["state"], "ALREADY_PROTECTED")
        self.assertEqual(self.source.read_bytes(), self.raw)

    def test_supervisor_activation_preserves_running_intent_and_checks_owner(self):
        run = self.root / "run"
        desired = run / "desired-state"
        desired.write_text("running\n")
        lock = run / "supervisor.lock"
        lock.mkdir()
        owner = lock / "pid"
        owner.write_text("1\n")
        marker = self.root / "config/canonical-candles-permanent"
        with self.assertRaises(ValueError):
            retirement.activate_permanent_history(self.root, self.h, False, supervisor_owned=True)
        owner.write_text(str(os.getppid()) + "\n")
        pid = run / "data-collector.pid"
        pid.write_text(str(os.getpid()))
        with self.assertRaises(ValueError):
            retirement.activate_permanent_history(self.root, self.h, False, supervisor_owned=True)
        self.assertFalse(marker.exists())
        pid.unlink()
        result = retirement.activate_permanent_history(self.root, self.h, False, supervisor_owned=True)
        self.assertEqual(result["state"], "PROTECTED")
        self.assertEqual(desired.read_text(), "running\n")
        self.assertEqual(self.source.read_bytes(), self.raw)

    def test_deployed_supervisor_activates_before_stopped_maintenance(self):
        deploy = self.root / "deploy"
        deploy.mkdir()
        repo = Path(__file__).resolve().parents[2]
        for source, target in (
            (repo / "deploy/qnext-ops-user", "qnext-ops-user"),
            (repo / "scripts/diagnostics/qnext_candle_retirement.py", "qnext-candle-retirement"),
            (repo / "scripts/diagnostics/qnext_research_archive.py", "qnext-research-archive"),
        ):
            shutil.copyfile(source, deploy / target)
        env = {**os.environ, "QNEXT_PRIVATE_ROOT": str(self.root),
               "QNEXT_MARKET_CORE_URL": "http://127.0.0.1:1"}
        for _ in range(2):
            result = subprocess.run(["/bin/bash", str(deploy / "qnext-ops-user"), "reconcile"],
                                    env=env, capture_output=True, text=True, timeout=20)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertTrue(retirement.permanent_market_history(self.root))
            self.assertEqual(self.source.read_bytes(), self.raw)
            self.assertEqual((self.root / "run/desired-state").read_text(), "stopped")
        self.assertFalse((self.root / "run/supervisor.lock").exists())

    def test_managed_profile_activates_only_with_verified_marker_and_shared_ownership(self):
        repo = Path(__file__).resolve().parents[2]
        script = (repo / "deploy/qnext-ops-user").read_text()
        start = script.index("configure_managed_storage_profile() {")
        end = script.index("start_service() {", start)
        functions = script[start:end]
        marker = self.root / "config/canonical-candles-permanent"
        def run(**extra):
            clean = {key: value for key, value in os.environ.items() if not key.startswith("QNEXT_")}
            env = {**clean, "PRIVATE_ROOT": str(self.root), "QNEXT_SHARED_UPSTOX": "1", **extra}
            return subprocess.run(["/bin/bash", "-ec", functions + '''
configure_managed_storage_profile
printf '%s %s %s\\n' "$QNEXT_PERMANENT_DEPENDENCY_OMISSION" "${QNEXT_PERMANENT_DEPENDENCY_FROM_UTC:-none}" "$QNEXT_BOUNDED_CURRENT_DAY_CACHE"
managed_storage_profile_identity
'''], env=env, capture_output=True, text=True, timeout=10)

        self.assertEqual(run().stdout.splitlines()[0], "0 none 1")
        marker.write_text("invalid")
        self.assertEqual(run().stdout.splitlines()[0], "0 none 1")
        marker.write_bytes(b"PERMANENT CANONICAL HISTORY/1\n")
        first = run()
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertRegex(first.stdout.splitlines()[0], r"^1 \d{4}-\d{2}-\d{2} 1$")
        self.assertEqual(first.stdout, run().stdout)
        self.assertEqual(run(QNEXT_SHARED_UPSTOX="0").stdout.splitlines()[0], "0 none 1")
        self.assertEqual(run(QNEXT_DIRECT_CANONICAL_ONLY="1").stdout.splitlines()[0], "0 none 1")
        self.assertNotEqual(run(QNEXT_SHARED_UPSTOX="0", QNEXT_PERMANENT_DEPENDENCY_OMISSION="1").returncode, 0)
        self.assertNotEqual(run(QNEXT_PERMANENT_DEPENDENCY_FROM_UTC="2026-02-30").returncode, 0)
        disabled = run(QNEXT_PERMANENT_DEPENDENCY_OMISSION="0", QNEXT_BOUNDED_CURRENT_DAY_CACHE="0")
        self.assertEqual(disabled.stdout.splitlines()[0], "0 none 0")
        self.assertNotEqual(first.stdout.splitlines()[1], disabled.stdout.splitlines()[1])

    def test_permanent_history_permission_failure_holds_cleanup(self):
        with patch.object(Path, "lstat", side_effect=PermissionError("fixture")):
            self.assertTrue(retirement.permanent_market_history(self.root))

    def test_bounded_batch_keeps_originals_without_backup_certificate(self):
        second = self.source.with_name("2026-10-02.jsonl")
        second.write_bytes(self.raw)
        os.utime(second, (self.now.timestamp()-172800,)*2)
        with patch.object(retirement, "certify", return_value=self.audit) as audit:
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h, max_days=8)
        self.assertEqual(audit.call_count, 2)
        self.assertEqual(report["processed_days"], 2)
        self.assertEqual(report["eligible_candidates_at_scan"], 2)
        self.assertEqual(report["retired_days"], 0)
        self.assertEqual(report["reclaimed_bytes"], 0)
        self.assertEqual(report["states"], {"PARITY_CERTIFIED_AWAITING_BACKUP_GATE": 2})
        self.assertTrue(self.source.exists())
        self.assertTrue(second.exists())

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

    def test_restore_combined_partition_bound_preserves_reference_and_overlay(self):
        (self.root / "config/candle-retirement-enabled").write_text(retirement.CONFIRM)
        archive = self.root / "backup.gz"
        with patch.object(retirement, "certify", return_value=self.audit):
            with patch.object(retirement, "backup_path", return_value=archive):
                report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
                self.assertEqual(report["state"], "RETIRED_WITH_VERIFIED_BACKUP")
                reference = Path(str(self.source) + ".ref")
                proof = reference.read_bytes()
                backup = archive.read_bytes()
                overlay = b'{"correction":1}\n'
                self.source.write_bytes(overlay)
                with patch.object(retirement, "MAX_BYTES", len(self.raw) + len(overlay) - 1):
                    with self.assertRaisesRegex(ValueError, "partition exceeds bound"):
                        retirement.restore_day(self.root, str(self.source.relative_to(self.root)), self.h)
                self.assertEqual(self.source.read_bytes(), overlay)
                self.assertEqual(reference.read_bytes(), proof)
                self.assertEqual(archive.read_bytes(), backup)
                # Exact-bound retry must succeed without duplicating the base.
                with patch.object(retirement, "MAX_BYTES", len(self.raw) + len(overlay)):
                    restored = retirement.restore_day(self.root, str(self.source.relative_to(self.root)), self.h)
                self.assertEqual(restored["state"], "RESTORED")
                self.assertEqual(self.source.read_bytes(), self.raw + overlay)
                self.assertFalse(reference.exists())

    def test_optional_dependencies_preserve_reference_budget_and_restore(self):
        (self.root / "config/candle-retirement-enabled").write_text(retirement.CONFIRM)
        archive = self.root / "backup.gz"
        proof = {"schema": "QNEXT.CANONICAL.DEPENDENCY/1", "fixture": "small"}
        for evidence, embedded in ((proof, True), ({**proof, "fixture": "x"*5000}, False)):
            with patch.object(retirement, "certify", return_value={**self.audit, "dependencies": evidence}):
                with patch.object(retirement, "backup_path", return_value=archive):
                    result = retirement.sweep(self.root, "fixture", self.now, "", self.h)
                    self.assertEqual(result["state"], "RETIRED_WITH_VERIFIED_BACKUP")
                    reference = Path(str(self.source) + ".ref")
                    self.assertLessEqual(reference.stat().st_size, 4096)
                    self.assertEqual("dependencies" in json.loads(reference.read_text()), embedded)
                    restored = retirement.restore_day(self.root, str(self.source.relative_to(self.root)), self.h)
                    self.assertEqual(restored["state"], "RESTORED")
                    self.assertEqual(self.source.read_bytes(), self.raw)
                    os.utime(self.source, (self.now.timestamp()-172800,)*2)

    def test_compressed_retirement_preserves_exact_content_and_interrupted_restore(self):
        raw = b"".join(json.dumps({"instrument_id": "NSE:NIFTY50", "timeframe": "5m",
                                  "fixture": hashlib.sha256(str(i).encode()).hexdigest()}).encode() + b"\n"
                       for i in range(500))
        source = Path(str(self.source) + ".gz")
        source.write_bytes(gzip.compress(raw, mtime=0))
        os.utime(source, (self.now.timestamp()-172800,)*2)
        # Coexisting correction overlays and retired references must be held.
        self.assertEqual(retirement.candidates(self.root, self.now, self.h), [])
        self.source.unlink()
        self.assertIn(source, [row[1] for row in retirement.candidates(self.root, self.now, self.h)])
        with patch.object(retirement, "certify", return_value=self.audit):
            report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
            self.assertEqual(report["state"], "PARITY_CERTIFIED_AWAITING_BACKUP_GATE")
            (self.root / "config/candle-retirement-enabled").write_text(retirement.CONFIRM)
            archive = self.root / "backup.gz"
            with patch.object(retirement, "backup_path", return_value=archive):
                report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
                self.assertEqual(report["state"], "RETIRED_WITH_VERIFIED_BACKUP")
                self.assertGreater(report["reclaimed_bytes"], 0)
                self.assertFalse(source.exists())
                self.assertEqual(gzip.decompress(archive.read_bytes()), raw)
                reference = Path(str(self.source) + ".ref")
                self.assertTrue(reference.exists())
                # Simulate a crash between reference publication and unlink.
                source.write_bytes(gzip.compress(raw + b"wrong", mtime=0))
                with self.assertRaises(ValueError):
                    retirement.restore_day(self.root, str(self.source.relative_to(self.root)), self.h)
                self.assertTrue(reference.exists())
                self.assertTrue(source.exists())
                source.write_bytes(gzip.compress(raw, mtime=0))
                overlay = b'{"correction":1}\n'
                self.source.write_bytes(overlay)
                result = retirement.restore_day(self.root, str(self.source.relative_to(self.root)), self.h)
                self.assertEqual(result["state"], "RESTORED")
                self.assertEqual(self.source.read_bytes(), raw + overlay)
                self.assertFalse(source.exists())
                self.assertFalse(reference.exists())

    def test_gzip_audit_bounds_and_corruption_hold_original(self):
        source = Path(str(self.source) + ".gz")
        self.source.unlink()
        source.write_bytes(gzip.compress(b"x" * 8192, mtime=0))
        with patch.object(retirement, "MAX_BYTES", 4096):
            # The explicit limit passed by callers is tested separately; a
            # small compressed payload cannot bypass a decoded byte limit.
            with self.h["regular_open"](source) as handle:
                with self.assertRaises(ValueError):
                    retirement.gzip_digest(handle, 4096)
        source.write_bytes(b"not gzip")
        with self.assertRaises(OSError):
            retirement.certify(self.root, "fixture", source, self.now.date(), self.h)
        self.assertTrue(source.exists())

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

    def test_rolling_expiry_scope_pins_and_active_writers(self):
        cutoff = self.now.date() - dt.timedelta(days=29)
        expired = self.now.date() - dt.timedelta(days=30)
        def put(symbol, tf, day, suffix=".jsonl", fresh=False):
            path = self.root / "storage/market" / symbol / tf / day.strftime("%Y/%m") / (day.isoformat() + suffix)
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            if not fresh:
                os.utime(path, (self.now.timestamp()-172800,)*2)
            else:
                os.utime(path, (self.now.timestamp(),)*2)
            return path

        expired_files = [
            put("NSE_NIFTY50", "1s", expired),
            put("NSE_NIFTY50", "5s", expired, ".jsonl.gz"),
            put("NSE_NIFTY50", "1m", expired),
            put("NSE_NIFTY50", "15s", expired, ".jsonl.ref"),
            put("OKX_BTC-USDT", "5s", expired),
            self.source,
        ]
        recent = put("NSE_NIFTY50", "1s", cutoff)
        calendar = put("NSE_NIFTY50", "1M", expired)
        pinned = put("BSE_SENSEX", "1s", expired)
        held = put("QNEXT_NIFTY-SYN+", "1s", expired)
        fresh = put("QNEXT_NIFTY-SYN+", "5s", expired, fresh=True)
        unknown = put("NSE_NIFTY50", "other", expired)
        recovery = self.root / "storage/research/synthetic/1s/2026/10/2026-10-01.jsonl"
        recovery.parent.mkdir(parents=True)
        recovery.write_bytes(b"protected")
        (self.root / "config/storage-kept-days.json").write_text(json.dumps({
            "schema": "QNEXT.STORAGE.KEEP/1", "kept": [{"symbol": "BSE_SENSEX", "date": expired.isoformat()}]
        }))
        self.assertEqual(retirement.expiry_sweep(self.root, self.now, self.h)["state"], "EXPIRY_DISABLED")
        (self.root / "config/candle-expiry-30d-enabled").write_text(retirement.EXPIRY_CONFIRM)
        (self.root / "run/desired-state").write_text("running")
        with self.assertRaises(ValueError):
            retirement.expiry_sweep(self.root, self.now, self.h)
        self.assertTrue(all(path.exists() for path in expired_files))
        (self.root / "run/desired-state").write_text("stopped")
        expected = sum(path.stat().st_blocks * 512 for path in expired_files)
        report = retirement.sweep(self.root, "fixture", self.now, "", self.h)
        self.assertEqual(report["state"], "EXPIRED")
        self.assertEqual(report["deleted_files"], len(expired_files))
        self.assertEqual(report["reclaimed_bytes"], expected)
        self.assertEqual(report["cutoff_utc"], cutoff.isoformat())
        self.assertTrue(all(not path.exists() for path in expired_files))
        self.assertTrue(all(path.exists() for path in (recent, calendar, pinned, held, fresh, unknown, recovery)))
        self.assertEqual(retirement.expiry_sweep(self.root, self.now, self.h)["state"], "EXPIRY_HELD")


    def test_permanent_history_blocks_automatic_manual_and_bulk_expiry(self):
        marker = self.root / "config/canonical-candles-permanent"
        marker.touch()
        (self.root / "config/candle-expiry-30d-enabled").write_text(retirement.EXPIRY_CONFIRM)
        (self.root / "config/candle-1s-retirement-enabled").write_text(retirement.ONE_SECOND_CONFIRM)
        self.assertFalse(retirement.expiry_enabled(self.root, self.h))
        self.assertIsNone(retirement.one_second_days(self.root, self.h))
        for kwargs in ({}, {"selected": ("NSE_NIFTY50", "2026-10-01")},
                       {"bulk_cutoff": self.now.date(), "include_calendar": True}):
            report = retirement.expiry_sweep(self.root, self.now, self.h, **kwargs)
            self.assertEqual(report["state"], "EXPIRY_HELD")
            self.assertEqual(report["deleted_files"], 0)
            self.assertTrue(self.source.exists())
        marker.unlink()
        marker.symlink_to(self.root / "missing")
        self.assertTrue(retirement.permanent_market_history(self.root))
        self.assertEqual(retirement.expiry_sweep(self.root, self.now, self.h)["state"], "EXPIRY_HELD")

    def test_manual_remove_protected_core_without_automatic_expiry(self):
        day = (self.now.date() - dt.timedelta(days=11)).isoformat()
        symbol = "NSE_NIFTY50"
        def put(key, tf, date):
            path = self.root / "storage/market" / key / tf / date[:4] / date[5:7] / (date + ".jsonl")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            os.utime(path, (self.now.timestamp()-172800,)*2)
            return path
        targets = [put(symbol, tf, day) for tf in ("1s", "5s", "1m", "15s")]
        preserved = [put(symbol, "1D", day), put("BSE_SENSEX", "1s", day), self.source]
        path = self.root / "run/storage-manual-remove.json"
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "QUEUED",
                   "symbol": symbol, "date": day, "requested_at": self.now.isoformat()}
        path.write_text(json.dumps(request))
        (self.root / "config/storage-kept-days.json").write_text(json.dumps({
            "schema": "QNEXT.STORAGE.KEEP/1", "kept": [{"symbol": symbol, "date": day}]
        }))
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        self.assertEqual(json.loads(path.read_text())["state"], "FAILED")
        self.assertTrue(all(p.exists() for p in targets))
        (self.root / "config/storage-kept-days.json").unlink()
        path.write_text(json.dumps(request))
        expected = sum(p.stat().st_blocks * 512 for p in targets)
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "EXPIRED")
        self.assertEqual(report["deleted_files"], 4)
        self.assertEqual(report["reclaimed_bytes"], expected)
        self.assertTrue(all(not p.exists() for p in targets))
        self.assertTrue(all(p.exists() for p in preserved))
        self.assertFalse(retirement.manual_remove_pass(self.root, self.now, self.h))

    def test_manual_remove_rejects_recent_date(self):
        path = self.root / "run/storage-manual-remove.json"
        path.write_text(json.dumps({"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "QUEUED",
            "symbol": "NSE_NIFTY50", "date": (self.now.date() - dt.timedelta(days=10)).isoformat(),
            "requested_at": self.now.isoformat()}))
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        self.assertEqual(json.loads(path.read_text())["state"], "FAILED")
        self.assertTrue(self.source.exists())

    def test_manual_optional_dataset_removal_is_exact_and_preserves_recovery(self):
        day = (self.now.date() - dt.timedelta(days=11)).isoformat()
        def put(base, date=day):
            path = self.root / "storage" / base / date[:4] / date[5:7] / (date + ".jsonl")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            os.utime(path, (self.now.timestamp()-172800,)*2)
            return path
        raw = put("raw/upstox")
        options = [put("research/options/" + tf) for tf in ("1s", "15s")]
        preserved = [put("research/synthetic/1s"), put("research-archive/options/1s"),
                     put("market/NSE_NIFTY50/1s"), put("raw/upstox", "2026-11-01")]
        request_path = self.root / "run/storage-manual-remove.json"
        for scope, targets in (("raw", [raw]), ("options", options)):
            request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "QUEUED",
                       "scope": scope, "symbol": scope, "date": day, "requested_at": self.now.isoformat()}
            request_path.write_text(json.dumps(request))
            (self.root / "config/storage-kept-days.json").write_text(json.dumps({
                "schema": "QNEXT.STORAGE.KEEP/1", "kept": [{"symbol": "NSE_NIFTY50", "date": day}]
            }))
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
            self.assertEqual(json.loads(request_path.read_text())["state"], "FAILED")
            self.assertTrue(all(p.exists() for p in targets))
            (self.root / "config/storage-kept-days.json").unlink()
            request_path.write_text(json.dumps(request))
            expected = sum(p.stat().st_blocks * 512 for p in targets)
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
            report = json.loads(request_path.read_text())
            self.assertEqual(report["state"], "EXPIRED")
            self.assertEqual(report["reclaimed_bytes"], expected)
            self.assertTrue(all(not p.exists() for p in targets))
            self.assertTrue(all(p.exists() for p in preserved))
            if scope == "raw":
                self.assertTrue(all(p.exists() for p in options))


    def test_recycle_all_expired_partitions_across_passes(self):
        cutoff = self.now.date() - dt.timedelta(days=29)
        expired = cutoff - dt.timedelta(days=1)
        def put(base, date):
            path = self.root / "storage" / base / date.strftime("%Y/%m") / (date.isoformat() + ".jsonl")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            os.utime(path, (self.now.timestamp()-172800,)*2)
            return path
        targets = [self.source, put("market/NSE_NIFTY50/1s", expired),
                   put("market/BSE_SENSEX/1m", expired), put("raw/upstox", expired)]
        targets += [put("research/options/1s", expired - dt.timedelta(days=i)) for i in range(13)]
        pinned_day = expired - dt.timedelta(days=20)
        preserved = [put("market/NSE_NIFTY50/1m", cutoff),
                     put("market/NSE_NIFTY50/1m", pinned_day), put("research/options/15s", pinned_day),
                     put("research/options/15s", cutoff), put("market/NSE_NIFTY50/1D", expired),
                     put("research/synthetic/1s", expired), put("research-archive/options/1s", expired)]
        (self.root / "config/storage-kept-days.json").write_text(json.dumps({
            "schema": "QNEXT.STORAGE.KEEP/1", "kept": [{"symbol": "NSE_NIFTY50", "date": pinned_day.isoformat()}]
        }))
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "QUEUED",
                   "scope": "recycle", "symbol": "all", "date": cutoff.isoformat(),
                   "requested_at": self.now.isoformat()}
        path = self.root / "run/storage-manual-remove.json"
        expected = sum(p.stat().st_blocks * 512 for p in targets)
        path.write_text(json.dumps(request))
        (self.root / "run/desired-state").write_text("running")
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        self.assertEqual(json.loads(path.read_text())["state"], "FAILED")
        self.assertTrue(all(p.exists() for p in targets))
        (self.root / "run/desired-state").write_text("stopped")
        path.write_text(json.dumps(request))
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        self.assertEqual(json.loads(path.read_text())["state"], "QUEUED")
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "COMPLETED")
        self.assertEqual(report["deleted_files"], len(targets))
        self.assertEqual(report["reclaimed_bytes"], expected)
        self.assertTrue(all(not p.exists() for p in targets))
        self.assertTrue(all(p.exists() for p in preserved))
        self.assertFalse(retirement.manual_remove_pass(self.root, self.now, self.h))


    def test_live_recycle_waits_for_active_off_proof_and_keeps_candles(self):
        cutoff = self.now.date() - dt.timedelta(days=29)
        old = cutoff - dt.timedelta(days=1)
        def put(base, day):
            path = self.root / "storage" / base / day.strftime("%Y/%m") / (day.isoformat() + ".jsonl")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            os.utime(path, (self.now.timestamp()-172800,)*2)
            return path
        options = put("research/options/1s", old)
        raw = put("raw/upstox", old)
        recent = put("research/options/1s", cutoff)
        journal = put("research/synthetic/1s", old)
        path = self.root / "run/storage-manual-remove.json"
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "QUEUED",
                   "scope": "recycle", "symbol": "all", "date": cutoff.isoformat(),
                   "requested_at": self.now.isoformat()}
        path.write_text(json.dumps(request))
        (self.root / "run/desired-state").write_text("running")
        expected = sum(p.stat().st_blocks * 512 for p in (options, raw, self.source))
        # No actual producer PID: the real guard fails closed.
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        self.assertEqual(json.loads(path.read_text())["state"], "WAITING_FOR_WRITERS")
        self.assertTrue(all(p.exists() for p in (options, raw, self.source)))
        def guard(root, scope, helpers):
            if scope == "raw":
                raise ValueError("raw capture still ON")
        with patch.object(retirement, "online_optional_guard", side_effect=guard):
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        partial = json.loads(path.read_text())
        self.assertEqual(partial["state"], "WAITING_FOR_WRITERS")
        self.assertEqual(partial["deleted_files"], 1)
        self.assertFalse(options.exists())
        self.assertTrue(raw.exists())
        with patch.object(retirement, "online_optional_guard", return_value=None):
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "WAITING_FOR_STOP")
        self.assertEqual(report["deleted_files"], 2)
        self.assertTrue(report["last_removal_at"])
        self.assertTrue(self.source.exists())
        self.assertTrue(recent.exists())
        self.assertTrue(journal.exists())
        self.assertFalse(raw.exists())
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        self.assertEqual(json.loads(path.read_text())["state"], "RECONFIRM_REQUIRED")
        self.assertTrue(self.source.exists())
        self.assertTrue(journal.exists())
        self.assertFalse(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        (self.root / "run/desired-state").write_text("stopped")
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "COMPLETED")
        self.assertEqual(report["deleted_files"], 3)
        self.assertEqual(report["reclaimed_bytes"], expected)


    def test_extended_recycle_preserves_overlap_pins_and_current_recovery(self):
        cutoff = self.now.date() - dt.timedelta(days=29)
        old = cutoff - dt.timedelta(days=60)
        def put(base, day):
            path = self.root / "storage" / base / day.strftime("%Y/%m") / (day.isoformat() + ".jsonl")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            os.utime(path, (self.now.timestamp()-172800,)*2)
            return path
        expired = [put("research/synthetic/1s", old),
                   put("market/NSE_NIFTY50/1D", old),
                   put("market/NSE_NIFTY50/1W", old),
                   put("market/NSE_NIFTY50/1M", old)]
        pinned = old + dt.timedelta(days=10)
        overlap = cutoff - dt.timedelta(days=1)
        retained = [put("research/synthetic/1s", cutoff),
                    put("research/synthetic/1s", pinned),
                    put("market/BSE_SENSEX/1W", pinned - dt.timedelta(days=2)),
                    put("market/NSE_NIFTY50/1M", overlap),
                    put("research-archive/synthetic/1s", old)]
        (self.root / "config/storage-kept-days.json").write_text(json.dumps({
            "schema": "QNEXT.STORAGE.KEEP/1", "kept": [{"symbol": "BSE_SENSEX", "date": pinned.isoformat()}]
        }))
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "QUEUED",
                   "scope": "recycle", "symbol": "all", "date": cutoff.isoformat(),
                   "requested_at": self.now.isoformat()}
        path = self.root / "run/storage-manual-remove.json"
        path.write_text(json.dumps(request))
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        self.assertTrue(all(p.exists() for p in expired))
        request["include_expired_recovery"] = True
        path.write_text(json.dumps(request))
        expected = sum(p.stat().st_blocks * 512 for p in expired)
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "COMPLETED")
        self.assertEqual(report["deleted_files"], len(expired))
        self.assertEqual(report["reclaimed_bytes"], expected)
        self.assertTrue(all(not p.exists() for p in expired))
        self.assertTrue(all(p.exists() for p in retained))


    def test_full_online_recycle_removes_expired_candles_and_journals(self):
        cutoff = self.now.date() - dt.timedelta(days=29)
        old = cutoff - dt.timedelta(days=50)
        def put(base, day):
            path = self.root / "storage" / base / day.strftime("%Y/%m") / (day.isoformat() + ".jsonl")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"fixture" * 1000)
            os.utime(path, (self.now.timestamp()-172800,)*2)
            return path
        targets = [self.source, put("research/synthetic/1s", old),
                   put("market/NSE_NIFTY50/1D", old), put("market/NSE_NIFTY50/1s", old)]
        retained = [put("market/NSE_NIFTY50/1m", cutoff),
                    put("research/synthetic/1s", cutoff),
                    put("market/NSE_NIFTY50/1M", cutoff-dt.timedelta(days=1))]
        path = self.root / "run/storage-manual-remove.json"
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "WAITING_FOR_STOP",
                   "scope": "recycle", "symbol": "all", "date": cutoff.isoformat(),
                   "requested_at": self.now.isoformat(), "include_expired_recovery": True}
        path.write_text(json.dumps(request))
        (self.root / "run/desired-state").write_text("running")
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        self.assertEqual(json.loads(path.read_text())["state"], "WAITING_FOR_WRITERS")
        self.assertTrue(all(p.exists() for p in targets))
        with patch.object(retirement, "online_history_guard", return_value=[]):
            with retirement.history_cleanup_lock(self.root):
                self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
                self.assertEqual(json.loads(path.read_text())["state"], "QUEUED")
                self.assertTrue(all(p.exists() for p in targets))
            expected = sum(p.stat().st_blocks * 512 for p in targets)
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "COMPLETED")
        self.assertEqual(report["reclaimed_bytes"], expected)
        self.assertEqual(report["deleted_files"], len(targets))
        self.assertTrue(all(not p.exists() for p in targets))
        self.assertTrue(all(p.exists() for p in retained))
        self.assertEqual((self.root / "run/desired-state").read_text(), "running")


    def test_daily_recycle_is_explicit_and_runs_once_per_utc_day(self):
        path = self.root / "run/storage-manual-remove.json"
        policy = self.root / "config/storage-policy.json"
        (self.root / "run/desired-state").write_text("running")
        self.assertFalse(retirement.manual_remove_pass(self.root, self.now, self.h, online=True, schedule_daily=True))
        self.assertTrue(self.source.exists())
        policy.write_text(json.dumps({"online_recycle_daily": True}))
        with patch.object(retirement, "online_history_guard", return_value=[]):
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True, schedule_daily=True))
            report = json.loads(path.read_text())
            self.assertTrue(report["automatic_daily"])
            self.assertEqual(report["state"], "COMPLETED")
            self.assertFalse(self.source.exists())
            self.assertFalse(retirement.manual_remove_pass(self.root, self.now, self.h, online=True, schedule_daily=True))
            tomorrow = self.now + dt.timedelta(days=1)
            self.assertTrue(retirement.manual_remove_pass(self.root, tomorrow, self.h, online=True, schedule_daily=True))
            self.assertEqual(json.loads(path.read_text())["date"], (tomorrow.date()-dt.timedelta(days=29)).isoformat())

    def test_online_individual_expiry_and_interrupted_report(self):
        path = self.root / "run/storage-manual-remove.json"
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "RUNNING",
                   "scope": "candles", "symbol": "NSE_NIFTY50", "date": "2026-10-01",
                   "requested_at": self.now.isoformat()}
        path.write_text(json.dumps(request))
        (self.root / "run/desired-state").write_text("running")
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        self.assertEqual(json.loads(path.read_text())["state"], "FAILED")
        self.assertTrue(self.source.exists())
        request["state"] = "QUEUED"
        path.write_text(json.dumps(request))
        with patch.object(retirement, "online_history_guard", return_value=[]):
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        self.assertEqual(json.loads(path.read_text())["state"], "EXPIRED")
        self.assertFalse(self.source.exists())
        self.assertEqual((self.root / "run/desired-state").read_text(), "running")


    def test_recycle_removes_candles_even_when_optional_recording_is_active(self):
        cutoff = self.now.date() - dt.timedelta(days=29)
        old = cutoff - dt.timedelta(days=50)
        option = self.root / "storage/research/options/1s" / old.strftime("%Y/%m") / (old.isoformat() + ".jsonl")
        option.parent.mkdir(parents=True, exist_ok=True)
        option.write_bytes(b"fixture")
        os.utime(option, (self.now.timestamp()-172800,)*2)
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "state": "WAITING_FOR_STOP",
                   "scope": "recycle", "symbol": "all", "date": cutoff.isoformat(),
                   "requested_at": self.now.isoformat(), "include_expired_recovery": True}
        path = self.root / "run/storage-manual-remove.json"
        path.write_text(json.dumps(request))
        (self.root / "run/desired-state").write_text("running")
        with patch.object(retirement, "online_history_guard", return_value=[]), \
                patch.object(retirement, "online_optional_guard", side_effect=ValueError("options recording active")):
            self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "WAITING_FOR_WRITERS")
        self.assertFalse(self.source.exists())
        self.assertTrue(option.exists())
        self.assertGreater(report["deleted_files"], 0)
        self.assertEqual((self.root / "run/desired-state").read_text(), "running")

    def test_legacy_waiting_request_requires_reconfirmation(self):
        path = self.root / "run/storage-manual-remove.json"
        path.write_text(json.dumps({"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1",
            "state": "WAITING_FOR_STOP", "scope": "recycle", "symbol": "all",
            "date": (self.now.date()-dt.timedelta(days=29)).isoformat(),
            "requested_at": self.now.isoformat(), "deleted_files": 3}))
        (self.root / "run/desired-state").write_text("running")
        self.assertTrue(retirement.manual_remove_pass(self.root, self.now, self.h, online=True))
        report = json.loads(path.read_text())
        self.assertEqual(report["state"], "RECONFIRM_REQUIRED")
        self.assertEqual(report["deleted_files"], 3)
        self.assertTrue(self.source.exists())



if __name__ == "__main__":
    unittest.main()
