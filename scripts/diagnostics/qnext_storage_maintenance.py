#!/usr/bin/env python3
"""Bounded storage maintenance; verified offline option archival only."""
import argparse
import datetime as dt
import fcntl
import http.client
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import signal
import stat
import subprocess
import sys
import tempfile
import time
import uuid

DEFAULT = {"schema": "QNEXT.STORAGE.POLICY/1", "raw_days": None, "raw_capture": "inherit", "online_recycle_daily": False, "canonical_dependency_from_utc": "inherit",
           "option_sampling": "inherit", "archive_enabled": False,
           "archive_after_days": 7, "research_auto_retire": False, "chart_cleanup": "off", "chart_cleanup_run": "", "log_rotation_enabled": True, "log_expiry_enabled": False,
           "log_keep_days": 30, "quant_quarantine_days": None, "lab_quarantine_days": None,
           "warning_percent": 80, "critical_percent": 90}
DAYS = (7, 15, 30, 90)
LOG_NAMES = ("market-core.log", "data-collector.log", "intelligence.log", "intelligence-lab.log")
LOG_PATTERN = re.compile(r"(?:market-core|data-collector|intelligence|intelligence-lab)\.log\.\d{8}T\d{6}Z\.[a-f0-9]{32}\.closed")
MIN_FREE = 10 * 1024**3
MAX_ENTRIES = 10000


def valid_dependency_cutover(value):
    if value in ("inherit", "off"):
        return True
    try:
        return isinstance(value, str) and dt.date.fromisoformat(value).isoformat() == value
    except ValueError:
        return False


def policy(root):
    path = root / "config/storage-policy.json"
    if path.parent.is_symlink() or path.is_symlink():
        raise ValueError("unsafe policy path")
    if not path.exists():
        return dict(DEFAULT)
    with path.open("rb") as handle:
        raw = handle.read(8193)
    if len(raw) > 8192:
        raise ValueError("storage policy exceeds size limit")
    data = json.loads(raw)
    if not isinstance(data, dict) or set(data) - set(DEFAULT):
        raise ValueError("unknown policy fields")
    p = {**DEFAULT, **data}
    if (p["schema"] != DEFAULT["schema"]
            or (p["raw_days"] is not None and (type(p["raw_days"]) is not int or p["raw_days"] not in (0, *DAYS)))
            or p["raw_capture"] not in ("inherit", "off", "on")
            or p["option_sampling"] not in ("inherit", "1s+15s", "15s", "off")
            or not valid_dependency_cutover(p["canonical_dependency_from_utc"])
            or type(p["online_recycle_daily"]) is not bool
            or type(p["archive_enabled"]) is not bool
            or type(p["research_auto_retire"]) is not bool
            or p["chart_cleanup"] not in ("off", "verify", "local", "external")
            or not isinstance(p["chart_cleanup_run"], str)
            or (p["chart_cleanup"] != "off" and (not re.fullmatch(r"[0-9]{13,16}", p["chart_cleanup_run"])
                or p["research_auto_retire"] or p["raw_capture"] != "off" or p["option_sampling"] != "off"))
            or type(p["archive_after_days"]) is not int or p["archive_after_days"] not in DAYS
            or type(p["log_rotation_enabled"]) is not bool
            or type(p["log_expiry_enabled"]) is not bool
            or type(p["log_keep_days"]) is not int or p["log_keep_days"] not in DAYS
            or any(p[key] is not None and (type(p[key]) is not int or p[key] not in (30, 90))
                   for key in ("quant_quarantine_days", "lab_quarantine_days"))
            or type(p["warning_percent"]) is not int or type(p["critical_percent"]) is not int
            or not 50 <= p["warning_percent"] < p["critical_percent"] <= 99):
        raise ValueError("invalid storage policy")
    return p


def archive_helpers():
    sibling = Path(__file__).with_name("qnext-research-archive")
    if not sibling.exists():
        sibling = Path(__file__).with_name("qnext_research_archive.py")
    return runpy.run_path(str(sibling))


def real_dir(path):
    return path.is_dir() and not path.is_symlink()


def atomic_report_named(root, report, filename):
    run = root / "run"
    fd, name = tempfile.mkstemp(prefix=".storage-maintenance-", dir=run)
    try:
        with os.fdopen(fd, "w") as handle:
            json.dump(report, handle)
            handle.flush()
            os.fchmod(handle.fileno(), 0o640)
            os.fsync(handle.fileno())
        os.replace(name, run / filename)
    finally:
        Path(name).unlink(missing_ok=True)


def atomic_report(root, report):
    atomic_report_named(root, report, "storage-maintenance.json")


def off_session(now):
    local = now.astimezone(dt.timezone(dt.timedelta(hours=5, minutes=30)))
    # Conservative window includes expiry/cash closing extensions.
    return local.weekday() >= 5 or local.hour < 9 or local.hour >= 17


def candidates(root, p, now, helpers):
    storage = root / "storage"
    research = storage / "research"
    options = research / "options"
    if not all(real_dir(path) for path in (storage, research, options)):
        return []
    result = []
    count = 0
    for interval in ("1s", "15s"):
        lane = options / interval
        if not real_dir(lane):
            continue
        for year in sorted(lane.iterdir()):
            if not real_dir(year) or not re.fullmatch(r"\d{4}", year.name):
                continue
            for month in sorted(year.iterdir()):
                if not real_dir(month) or not re.fullmatch(r"\d{2}", month.name):
                    continue
                for source in sorted(month.iterdir()):
                    count += 1
                    if count > MAX_ENTRIES:
                        raise ValueError("research scan exceeds bounded entry count")
                    if not re.fullmatch(r"\d{4}-\d{2}-\d{2}\.jsonl", source.name):
                        continue
                    day = source.name[:-6]
                    try:
                        date = dt.date.fromisoformat(day)
                        if (date.strftime("%Y/%m") != year.name + "/" + month.name
                                or (now.date() - date).days < p["archive_after_days"]):
                            continue
                        info = helpers["eligible"](source, date, now)
                        if info.st_dev != root.stat().st_dev:
                            continue
                        _, archive, _ = helpers["paths"](root, interval, day)
                    except (OSError, ValueError):
                        continue
                    result.append((day, interval, info, archive))
    return sorted(result, key=lambda item: (item[0], item[1]))


def research_backup_path(root, interval, day, helpers):
    return helpers["option_backup_path"](root, interval, day, create=True)


def backup_verified_archive(root, interval, day, archive, helpers):
    backup = research_backup_path(root, interval, day, helpers)
    expected = helpers["manifest_digest"](archive)
    if helpers["archive_digest"](archive) != expected:
        raise ValueError("local research archive checksum mismatch")
    if not backup.exists() and not backup.is_symlink():
        fs = os.statvfs(backup.parent)
        if fs.f_bavail * fs.f_frsize < archive.stat().st_size + 1024**3:
            raise ValueError("insufficient backup filesystem reserve")
        fd, name = tempfile.mkstemp(prefix=".backup-", dir=backup.parent)
        temp = Path(name)
        try:
            with os.fdopen(fd, "wb") as output, helpers["regular_open"](archive) as source:
                fingerprint = helpers["identity"](os.fstat(source.fileno()))
                helpers["digest"](source, output)
                output.flush()
                os.fchmod(output.fileno(), 0o640)
                os.fsync(output.fileno())
                helpers["stable"](archive, source, fingerprint)
            if helpers["archive_digest"](temp) != expected:
                raise ValueError("backup copy checksum mismatch")
            helpers["publish_no_replace"](temp, backup)
        finally:
            temp.unlink(missing_ok=True)
    if helpers["archive_digest"](backup) != expected:
        raise ValueError("external backup checksum mismatch")
    manifest = helpers["manifest_path"](backup)
    if not manifest.exists() and not manifest.is_symlink():
        helpers["publish_manifest"](backup, expected)
    if helpers["manifest_digest"](backup) != expected:
        raise ValueError("external backup manifest mismatch")
    return expected


# This certification is host-provisioned, not a web UI bypass. The
# operator must certify closed optional files have no external writers or
# readers that require the original files during an active runtime.
POST_CLOSE_CERTIFICATE = b"OPTION RECORDING OFF; CLOSED OPTION READERS AND WRITERS VERIFIED"


def post_close_retirement_ready(root, p, now, helpers):
    # Explicit external retirement is independent of local archive staging.
    if not off_session(now) or not p["research_auto_retire"]:
        return False
    if p["option_sampling"] != "off":
        return False
    marker = root / "config/research-post-close-certified"
    if not real_dir(marker.parent):
        return False
    try:
        with helpers["regular_open"](marker) as handle:
            if handle.read(256).strip() != POST_CLOSE_CERTIFICATE:
                return False
        # Reconcile holds the lifecycle lock. A fixed loopback endpoint
        # proves the *running* binary loaded OFF; saved policy is not proof.
        conn = http.client.HTTPConnection("127.0.0.1", 18080, timeout=3)
        try:
            conn.request("GET", "/api/v1/feed-status", headers={"Accept": "application/json"})
            response = conn.getresponse()
            if response.status != 200:
                return False
            raw = response.read(4 * 1024 * 1024 + 1)
            if len(raw) > 4 * 1024 * 1024:
                return False
            feed = json.loads(raw)
            if not isinstance(feed, dict) or feed.get("option_recording") != "off":
                return False
            session = feed.get("telemetry", {}).get("system_flow", {}).get("market_session", {})
            local_day = now.astimezone(dt.timezone(dt.timedelta(hours=5, minutes=30))).date().isoformat()
            return (session.get("date_ist") == local_day
                    and session.get("cash_phase") in ("CLOSED", "OUTSIDE_SESSION")
                    and isinstance(session.get("certified_until"), str)
                    and local_day < session["certified_until"])
        finally:
            conn.close()
    except (OSError, ValueError, AttributeError, TypeError, http.client.HTTPException):
        return False


def candle_day_certificate(root, interval, day, expected, helpers):
    """Require explicit historical evidence, never infer old scope from current subscriptions."""
    config = root / "config"
    directory = config / "research-candle-certificates"
    if not real_dir(config) or not real_dir(directory):
        return False
    try:
        path = directory / (day + "-" + interval + ".json")
        with helpers["regular_open"](path) as handle:
            raw = handle.read(16385)
        if len(raw) > 16384:
            return False
        receipt = json.loads(raw)
        if not isinstance(receipt, dict):
            return False
        allowed = {"QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+", "QNEXT:BANKNIFTY-SYN",
                   "QNEXT:MIDCPNIFTY-SYN", "QNEXT:FINNIFTY-SYN", "QNEXT:SENSEX-SYN",
                   "QNEXT:BANKEX-SYN"}
        scope = receipt.get("instruments")
        return (receipt.get("schema") == "QNEXT.RESEARCH.CANDLE_CERTIFICATE/1"
                and receipt.get("day") == day and receipt.get("interval") == interval
                and receipt.get("source_sha256") == expected[0]
                and receipt.get("source_bytes") == expected[1]
                and receipt.get("historical_scope_verified") is True
                and receipt.get("volume_authority_verified") is True
                and receipt.get("recovery_dependencies_verified") is True
                and isinstance(scope, dict) and bool(scope) and set(scope) <= allowed
                and all(isinstance(row, dict) and set(row) == {"1s", "5s", "1m"}
                        and all(state == "VERIFIED" for state in row.values())
                        for row in scope.values()))
    except (OSError, ValueError, TypeError):
        return False


def retire_backed_up_research(root, p, now, helpers, post_close=False):
    # Called under supervisor lifecycle lock. Never stop/restart any feed.
    # Online mode is strictly optional and separately host certified.
    if not p["research_auto_retire"] or not off_session(now):
        return {"state": "DISABLED_OR_MARKET_WINDOW"}
    if post_close:
        if not post_close_retirement_ready(root, p, now, helpers):
            return {"state": "POST_CLOSE_BLOCKED", "notice": "Requires certified closed-option readers/writers and active recording OFF."}
    else:
        helpers["check_offline"](root / "run")
    rows = candidates(root, p, now, helpers)
    blocked = None
    blocked_count = 0
    for day, interval, info, archive in rows:
        lock = root / "run/research-archive.lock"
        with os.fdopen(os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as handle:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            # An existing local archive can identify a held day even when the
            # backup mount is not provisioned. Direct external archives need
            # no local copy; their manifest is the exact-source receipt key.
            local_expected = helpers["manifest_digest"](archive) if archive.is_file() and not archive.is_symlink() else None
            if local_expected is not None and not candle_day_certificate(root, interval, day, local_expected, helpers):
                blocked_count += 1
                if blocked is None:
                    blocked = {"state": "CANDLE_CERTIFICATION_REQUIRED", "day": day, "interval": interval}
                continue
            backup = research_backup_path(root, interval, day, helpers)
            try:
                expected = helpers["manifest_digest"](backup)
            except FileNotFoundError:
                blocked_count += 1
                if blocked is None:
                    blocked = {"state": "BACKUP_REQUIRED", "day": day, "interval": interval}
                continue
            if local_expected is not None and expected != local_expected:
                raise ValueError("external backup differs from staged local archive")
            if not candle_day_certificate(root, interval, day, expected, helpers):
                blocked_count += 1
                if blocked is None:
                    blocked = {"state": "CANDLE_CERTIFICATION_REQUIRED", "day": day, "interval": interval,
                               "notice": "Verify historical scope, 1s/5s/1m candles, volume and recovery dependencies."}
                continue
            # operation() verifies the external archive against the still
            # present original and rechecks its identity before unlink.
            if post_close:
                if not post_close_retirement_ready(root, policy(root), dt.datetime.now(dt.timezone.utc), helpers):
                    return {"state": "POST_CLOSE_BLOCKED", "notice": "Policy, time window or active recording changed."}
            else:
                helpers["check_offline"](root / "run")
            def guard():
                if not candle_day_certificate(root, interval, day, expected, helpers):
                    raise ValueError("candle day certificate missing or changed before unlink")
                if helpers["manifest_digest"](backup) != expected:
                    raise ValueError("backup receipt changed before unlink")
                if post_close:
                    if not post_close_retirement_ready(root, policy(root), dt.datetime.now(dt.timezone.utc), helpers):
                        raise ValueError("post-close retirement prerequisites changed before unlink")
                else:
                    helpers["check_offline"](root / "run")
            result = helpers["operation"](root, interval, day, "retire", confirmed=True, now=now,
                                          before_retire=guard, option_backup=backup)
            return {"state": "RETIRED_WITH_VERIFIED_BACKUP", "day": day, "interval": interval,
                    "post_close": post_close, "source_allocated_bytes": info.st_blocks * 512,
                    "blocked_days_skipped": blocked_count, "reclaimed_bytes": result["potential_savings_bytes"], **result}
    if blocked is not None:
        blocked["blocked_days"] = blocked_count
        return blocked
    return {"state": "NO_STAGED_ARCHIVE"}


def research_pass(root, p, now, helpers):
    if not p["archive_enabled"] and not p["research_auto_retire"]:
        return {"state": "DISABLED"}
    if not off_session(now):
        return {"state": "MARKET_WINDOW"}
    rows = candidates(root, p, now, helpers)
    if p["research_auto_retire"]:
        # Make forward progress even when older days are held for certification.
        # Never create another local compressed copy in automatic mode.
        def staged_priority(row):
            day, interval, _, archive = row
            if not archive.is_file() or archive.is_symlink():
                return 2
            expected = helpers["manifest_digest"](archive)
            return 0 if candle_day_certificate(root, interval, day, expected, helpers) else 1
        rows = sorted(rows, key=staged_priority)
        if not rows:
            return {"state": "NO_ELIGIBLE_DATA"}
        lock = root / "run/research-archive.lock"
        with os.fdopen(os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as handle:
            try:
                fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return {"state": "BUSY"}
            backed_up = 0
            for day, interval, info, archive in rows:
                backup = research_backup_path(root, interval, day, helpers)
                manifest = helpers["manifest_path"](backup)
                if backup.is_symlink() or manifest.is_symlink():
                    raise ValueError("unsafe external option archive")
                if backup.is_file() and manifest.is_file():
                    # Metadata only here; full digest checked by retirement.
                    helpers["manifest_digest"](backup)
                    backed_up += 1
                    continue
                if archive.is_file() and not archive.is_symlink():
                    backup_verified_archive(root, interval, day, archive, helpers)
                elif os.path.lexists(backup):
                    # Recover an interrupted archive publication without
                    # replacing any existing file or trusting its name.
                    source, _, _ = helpers["paths"](root, interval, day)
                    with helpers["regular_open"](source) as original:
                        fingerprint = helpers["identity"](os.fstat(original.fileno()))
                        if fingerprint != helpers["identity"](info):
                            raise ValueError("source changed before archive recovery")
                        expected = helpers["digest"](original)
                        if helpers["archive_digest"](backup) != expected:
                            raise ValueError("interrupted backup differs from source")
                        helpers["stable"](source, original, fingerprint)
                        helpers["publish_manifest"](backup, expected)
                else:
                    if os.path.lexists(manifest):
                        raise ValueError("external option manifest without archive")
                    helpers["operation"](root, interval, day, "archive", now=now, option_backup=backup)
                return {"state": "BACKED_UP_AWAITING_OFFLINE", "day": day, "interval": interval,
                        "external_only": not archive.is_file(), "reclaimed_bytes": 0}
            return {"state": "BACKED_UP_AWAITING_OFFLINE", "backed_up_days": backed_up, "reclaimed_bytes": 0}
    for day, interval, info, archive in rows:
        if archive.exists() or archive.is_symlink():
            return {"state": "AWAITING_RETIREMENT", "day": day, "interval": interval,
                    "source_bytes": info.st_size, "notice": "Original retained; verify/retire offline with archive utility."}
    if not rows:
        return {"state": "NO_ELIGIBLE_DATA"}
    day, interval, info, archive = rows[0]
    fs = os.statvfs(root)
    if fs.f_bavail * fs.f_frsize < info.st_size + MIN_FREE:
        return {"state": "LOW_FREE_SPACE", "day": day, "interval": interval}
    lock = root / "run/research-archive.lock"
    with os.fdopen(os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as handle:
        try:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return {"state": "BUSY"}
        result = helpers["operation"](root, interval, day, "archive", now=now)
    return {"state": "ARCHIVED_ORIGINAL_RETAINED", "day": day, "interval": interval, **result,
            "reclaimed_bytes": 0}


def rotate_closed_logs(root, p, now, helpers):
    # Called only by stopped supervisor while holding its existing lock.
    if not p["log_rotation_enabled"]:
        return
    helpers["check_offline"](root / "run")
    logs = root / "logs"
    if not real_dir(logs):
        return
    rotated = logs / "rotated"
    rotated.mkdir(mode=0o750, exist_ok=True)
    if not real_dir(rotated):
        raise ValueError("unsafe rotated log directory")
    for name in LOG_NAMES:
        source = logs / name
        if not source.exists() or source.is_symlink():
            continue
        info = source.lstat()
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_size < 32 * 1024**2:
            continue
        destination = rotated / (name + "." + now.strftime("%Y%m%dT%H%M%SZ") + "." + uuid.uuid4().hex + ".closed")
        os.rename(source, destination)
        helpers["sync_directory"](rotated)
        helpers["sync_directory"](logs)


def log_pass(root, p, now, helpers):
    if not p["log_rotation_enabled"]:
        return {"state": "DISABLED"}
    if not off_session(now):
        return {"state": "MARKET_WINDOW"}
    logs = root / "logs"
    rotated = logs / "rotated"
    if not real_dir(logs) or not real_dir(rotated):
        return {"state": "NO_ROTATED_LOGS"}
    import gzip
    files = sorted(rotated.iterdir())
    if len(files) > MAX_ENTRIES:
        raise ValueError("rotated log scan exceeds bounded entry count")
    for source in files:
        if not LOG_PATTERN.fullmatch(source.name):
            continue
        info = source.lstat()
        if (not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
                or now.timestamp() - info.st_mtime < 86400):
            continue
        archive = source.with_name(source.name + ".gz")
        if archive.exists() or archive.is_symlink():
            return {"state": "EXISTING_ARCHIVE_REVIEW", "file": source.name}
        fs = os.statvfs(root)
        if fs.f_bavail * fs.f_frsize < info.st_size + MIN_FREE:
            return {"state": "LOW_FREE_SPACE"}
        fd, name = tempfile.mkstemp(prefix=".log-", dir=rotated)
        temp = Path(name)
        try:
            with os.fdopen(fd, "wb") as output, helpers["regular_open"](source) as original:
                fingerprint = helpers["identity"](os.fstat(original.fileno()))
                if fingerprint != helpers["identity"](info):
                    raise ValueError("rotated log changed")
                with gzip.GzipFile(filename="", mode="wb", fileobj=output, compresslevel=6, mtime=0) as packed:
                    expected = helpers["digest"](original, packed)
                output.flush()
                os.fchmod(output.fileno(), 0o640)
                os.fsync(output.fileno())
                if helpers["archive_digest"](temp) != expected:
                    raise ValueError("log archive verification failed")
                helpers["stable"](source, original, fingerprint)
                helpers["publish_no_replace"](temp, archive)
                helpers["publish_manifest"](archive, expected)
                helpers["stable"](source, original, fingerprint)
                source.unlink()
                helpers["sync_directory"](rotated)
            return {"state": "COMPRESSED", "file": archive.name,
                    "reclaimed_bytes": max(0, info.st_blocks * 512 - archive.stat().st_blocks * 512
                                           - helpers["manifest_path"](archive).stat().st_blocks * 512)}
        finally:
            temp.unlink(missing_ok=True)
    if not p["log_expiry_enabled"]:
        return {"state": "NO_ELIGIBLE_LOGS", "expiry": "DISABLED"}
    for archive in files:
        if not archive.name.endswith(".gz") or not LOG_PATTERN.fullmatch(archive.name[:-3]):
            continue
        info = archive.lstat()
        manifest = helpers["manifest_path"](archive)
        if (not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
                or now.timestamp() - info.st_mtime < p["log_keep_days"] * 86400
                or not manifest.is_file() or manifest.is_symlink()
                or archive.with_name(archive.name[:-3]).exists()
                or archive.with_name(archive.name[:-3]).is_symlink()):
            continue
        # Only rotate-produced, verified diagnostic archives are eligible.
        if helpers["archive_digest"](archive) != helpers["manifest_digest"](archive):
            raise ValueError("rotated log checksum mismatch")
        size = info.st_blocks * 512 + manifest.stat().st_blocks * 512
        archive.unlink()
        manifest.unlink()
        helpers["sync_directory"](rotated)
        return {"state": "EXPIRED", "file": archive.name, "reclaimed_bytes": size}
    return {"state": "NO_ELIGIBLE_LOGS"}


def sweep(root, p, now):
    run = root / "run"
    if not real_dir(run):
        raise ValueError("unsafe run directory")
    lock = run / "storage-maintenance.lock"
    with os.fdopen(os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as handle:
        try:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return
        try:
            last = float(handle.read(64))
        except ValueError:
            last = 0
        if 0 <= now.timestamp() - last < 3600:
            return
        handle.seek(0)
        handle.truncate()
        handle.write(str(now.timestamp()))
        handle.flush()
        fs = os.statvfs(root)
        used = round(100 * (fs.f_blocks - fs.f_bfree) / max(1, fs.f_blocks), 2)
        level = "CRITICAL" if used >= p["critical_percent"] else "WARNING" if used >= p["warning_percent"] else "NORMAL"
        report = {"schema": "QNEXT.STORAGE.MAINTENANCE/1", "checked_at": now.isoformat(),
                  "state": "RUNNING", "disk_used_percent": used, "capacity_state": level}
        history = []
        previous = run / "storage-maintenance.json"
        if previous.is_file() and not previous.is_symlink():
            try:
                with previous.open("rb") as old:
                    raw = old.read(65537)
                if len(raw) <= 65536:
                    prior = json.loads(raw)
                    if isinstance(prior, dict):
                        history = prior.get("history", []) if isinstance(prior.get("history"), list) else []
                        if prior.get("state") in ("COMPLETE", "FAILED"):
                            history.append({key: prior.get(key) for key in ("checked_at", "state", "research", "logs")})
            except (OSError, ValueError):
                pass
        report["history"] = history[-12:]
        atomic_report(root, report)
        helpers = archive_helpers()
        for key, action in (("research", research_pass), ("logs", log_pass)):
            try:
                report[key] = ({"state": "CHART_CLEANUP_MODE"} if key == "research" and p["chart_cleanup"] != "off"
                               else action(root, p, now, helpers))
            except Exception as exc:
                report[key] = {"state": "FAILED", "error": str(exc)[:500]}
        report["state"] = "FAILED" if any(report[key]["state"] == "FAILED" for key in ("research", "logs")) else "COMPLETE"
        atomic_report(root, report)


def audit_research_day(root, interval, day, instruments, binary, helpers, now):
    """Read-only preflight of the exact source and operator-supplied historical scope."""
    if interval not in ("1s", "15s") or not day or not instruments or len(instruments) > 7:
        raise ValueError("provide interval, closed UTC day and historical instrument scope")
    allowed = {"QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+", "QNEXT:BANKNIFTY-SYN",
               "QNEXT:MIDCPNIFTY-SYN", "QNEXT:FINNIFTY-SYN", "QNEXT:SENSEX-SYN", "QNEXT:BANKEX-SYN"}
    if len(set(instruments)) != len(instruments) or not set(instruments) <= allowed:
        raise ValueError("invalid or duplicate historical synthetic instrument")
    if binary is None or not binary.is_absolute() or not binary.is_file():
        raise ValueError("absolute installed Market Core binary required")
    source, _, date = helpers["paths"](root, interval, day)
    before = helpers["eligible"](source, date, now)
    reports = {}
    for instrument in sorted(instruments):
        try:
            result = subprocess.run([str(binary), "--audit-canonical-day", str(root / "storage"),
                                     instrument, day], check=True, capture_output=True, timeout=30)
            audit = json.loads(result.stdout)
            lanes = audit.get("lanes", [])
            pairs = audit.get("pairs", [])
            passed = (audit.get("instrument_id") == instrument and audit.get("utc_day") == day
                      and len(lanes) == 3 and {lane.get("timeframe") for lane in lanes} == {"1s", "5s", "1m"}
                      and all(lane.get("complete_regular_window") is True
                              and lane.get("expected_regular_buckets", 0) > 0
                              and lane.get("present") == lane.get("expected_regular_buckets")
                              and lane.get("missing") == 0 and lane.get("invalid") == 0
                              and lane.get("degraded_quality") == 0 for lane in lanes)
                      and len(pairs) == 2
                      and {(pair.get("source"), pair.get("target")) for pair in pairs} == {("1s", "5s"), ("5s", "1m")}
                      and all(pair.get("checked") is True and pair.get("compared", 0) > 0
                              and pair.get("mismatched") == 0 for pair in pairs))
            reports[instrument] = {"state": "CANDLE_PARITY_PASSED" if passed else "CANDLE_PARITY_BLOCKED",
                                   "audit": audit}
        except (OSError, ValueError, TypeError, AttributeError, subprocess.SubprocessError) as exc:
            reports[instrument] = {"state": "AUDIT_FAILED", "error": str(exc)[:500]}
    if helpers["identity"](source.lstat()) != helpers["identity"](before):
        raise ValueError("source changed during audit")
    passed = all(row["state"] == "CANDLE_PARITY_PASSED" for row in reports.values())
    return {"schema": "QNEXT.RESEARCH.CANDLE_PREFLIGHT/1", "day": day, "interval": interval,
            "state": "CANDLE_PARITY_PASSED" if passed else "CANDLE_PARITY_BLOCKED",
            "source_bytes": before.st_size, "instruments": reports,
            "deletion_authorized": False,
            "notice": "Historical scope, source OHLC/volume authority, calendars, dependencies and backup require independent certification. No receipt generated."}


# Historical provider keys, not the currently enabled market configuration.
CHART_SCOPE = {
    "NSE_INDEX|NIFTY 50": ("QNEXT:NIFTY-SYN", "QNEXT:NIFTY-SYN+"),
    "NSE_INDEX|NIFTY BANK": ("QNEXT:BANKNIFTY-SYN",),
    "NSE_INDEX|NIFTY MID SELECT": ("QNEXT:MIDCPNIFTY-SYN",),
    "NSE_INDEX|NIFTY FIN SERVICE": ("QNEXT:FINNIFTY-SYN",),
    "BSE_INDEX|SENSEX": ("QNEXT:SENSEX-SYN",),
    "BSE_INDEX|BANKEX": ("QNEXT:BANKEX-SYN",),
}


def chart_source_scope(root, interval, day, helpers):
    source, _, date = helpers["paths"](root, interval, day)
    digest = hashlib.sha256()
    scope = set()
    size = 0
    with helpers["regular_open"](source) as handle:
        identity = helpers["identity"](os.fstat(handle.fileno()))
        while line := handle.readline(65537):
            if len(line) > 65536 or not line.endswith(b"\n"):
                raise ValueError("unknown or truncated option record")
            row = json.loads(line)
            key = row.get("underlying_key", "").upper()
            if row.get("schema") != "QNEXT.RESEARCH.OPTION_SNAPSHOT/1" or row.get("interval") != interval or key not in CHART_SCOPE:
                raise ValueError("unknown historical option scope")
            scope.update(CHART_SCOPE[key])
            digest.update(line)
            size += len(line)
        helpers["stable"](source, handle, identity)
    if not scope:
        raise ValueError("empty option source")
    return source, identity, (digest.hexdigest(), size), sorted(scope)


def chart_cleanup(root, p, now, binary, helpers):
    mode, run_id = p["chart_cleanup"], p["chart_cleanup_run"]
    if mode == "off":
        return
    helpers["check_offline"](root / "run")
    if not off_session(now):
        return
    status = root / "run/chart-cleanup.json"
    report = {}
    if status.exists() or status.is_symlink():
        with helpers["regular_open"](status) as handle:
            report = json.loads(handle.read(65536))
    if report.get("run") != run_id or report.get("mode") != mode:
        report = dict(run=run_id, mode=mode, state="RUNNING", cursor="", scanned=0,
                      verified=0, held=0, verified_bytes=0, reclaimed_bytes=0,
                      before_free_bytes=os.statvfs(root).f_bavail * os.statvfs(root).f_frsize)
    if report.get("state") in ("COMPLETE", "COMPLETE_WITH_HELD", "NO_ELIGIBLE_DATA"):
        # Normalize legacy terminal reports that incorrectly hid held files.
        state = "COMPLETE_WITH_HELD" if report.get("held", 0) else ("COMPLETE" if report.get("scanned", 0) else "NO_ELIGIBLE_DATA")
        if state != report["state"]:
            report["state"] = state
            atomic_report_named(root, report, status.name)
        return
    rows = candidates(root, p, now, helpers)
    remaining = [r for r in rows if r[0] + r[1] > report["cursor"]]
    report["remaining"] = len(remaining)
    report["checked_at"] = now.isoformat()
    if not remaining:
        report["state"] = "COMPLETE_WITH_HELD" if report["held"] else ("COMPLETE" if report["scanned"] else "NO_ELIGIBLE_DATA")
    atomic_report_named(root, report, status.name)
    if not remaining:
        return
    day, interval, info, archive = remaining[0]
    lock = root / "run/research-archive.lock"
    with os.fdopen(os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as handle:
        fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        try:
            source, identity, expected, instruments = chart_source_scope(root, interval, day, helpers)
            audit = audit_research_day(root, interval, day, instruments, binary, helpers, now)
            if audit["state"] != "CANDLE_PARITY_PASSED" or helpers["identity"](source.lstat()) != identity:
                raise ValueError("missing, degraded or mismatched saved candles")
            report["verified"] += 1
            report["verified_bytes"] += info.st_blocks * 512
            if mode != "verify":
                backup = research_backup_path(root, interval, day, helpers) if mode == "external" else archive
                override = {"option_backup": backup} if mode == "external" else {}
                if not backup.exists():
                    if mode == "local":
                        fs = os.statvfs(root)
                        if fs.f_bavail * fs.f_frsize < info.st_size + 1024**3:
                            raise ValueError("insufficient local space for verified compression")
                    helpers["operation"](root, interval, day, "archive", now=now, **override)
                if not helpers["manifest_path"](backup).exists():
                    if helpers["archive_digest"](backup) != expected:
                        raise ValueError("archive differs from audited source")
                    helpers["publish_manifest"](backup, expected)
                if helpers["manifest_digest"](backup) != expected:
                    raise ValueError("archive differs from audited source")
                archive_identity = helpers["identity"](backup.lstat())
                def guard():
                    helpers["check_offline"](root / "run")
                    current = policy(root)
                    if (current["chart_cleanup"], current["chart_cleanup_run"]) != (mode, run_id) or not off_session(dt.datetime.now(dt.timezone.utc)):
                        raise ValueError("cleanup authorization or maintenance window changed")
                    if helpers["identity"](source.lstat()) != identity or helpers["identity"](backup.lstat()) != archive_identity or helpers["manifest_digest"](backup) != expected:
                        raise ValueError("audited source or archive changed")
                result = helpers["operation"](root, interval, day, "retire", confirmed=True, now=now, before_retire=guard, **override)
                report["reclaimed_bytes"] += result["potential_savings_bytes"]
            report["last"] = day + " " + interval + ": " + ("verified" if mode == "verify" else "retired")
        except (OSError, ValueError, TypeError, AttributeError, EOFError, subprocess.SubprocessError) as exc:
            report["held"] += 1
            report["last"] = day + " " + interval + ": held — " + str(exc)[:180]
        report["scanned"] += 1
        report["cursor"] = day + interval
        report["remaining"] -= 1
        report["after_free_bytes"] = os.statvfs(root).f_bavail * os.statvfs(root).f_frsize
        if not report["remaining"]:
            report["state"] = "COMPLETE_WITH_HELD" if report["held"] else "COMPLETE"
        atomic_report_named(root, report, status.name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("action", choices=("runtime-env", "sweep", "rotate-closed-logs", "retire-backed-up-research", "retire-after-close", "audit-research-day", "chart-cleanup"))
    parser.add_argument("--day")
    parser.add_argument("--interval")
    parser.add_argument("--instrument", action="append", default=[])
    parser.add_argument("--market-core", type=Path)
    args = parser.parse_args()
    try:
        root = args.root
        if root.is_symlink() or root.resolve(strict=True) == Path("/"):
            raise ValueError("unsafe private root")
        root = root.resolve(strict=True)
        p = policy(root)
        now = dt.datetime.now(dt.timezone.utc)
        if args.action == "chart-cleanup":
            if p["chart_cleanup"] == "off":
                return 0
            started = time.monotonic()
            helpers = archive_helpers()
            for _ in range(8):
                chart_cleanup(root, p, now, args.market_core, helpers)
                with helpers["regular_open"](root / "run/chart-cleanup.json") as handle:
                    progress = json.loads(handle.read(65536))
                if progress.get("state") in ("COMPLETE", "COMPLETE_WITH_HELD", "NO_ELIGIBLE_DATA") or time.monotonic() - started > 25 or policy(root) != p:
                    break
            return 0
        if args.action == "audit-research-day":
            report = audit_research_day(root, args.interval, args.day, args.instrument,
                                        args.market_core, archive_helpers(), now)
            print(json.dumps(report))
            return 0 if report["state"] == "CANDLE_PARITY_PASSED" else 3
        if args.action == "runtime-env":
            print("inherit" if p["raw_days"] is None else p["raw_days"], p["option_sampling"], p["raw_capture"], p["canonical_dependency_from_utc"])
        elif args.action == "rotate-closed-logs":
            rotate_closed_logs(root, p, now, archive_helpers())
        elif args.action in ("retire-backed-up-research", "retire-after-close"):
            if not p["research_auto_retire"]:
                return 0
            post_close = args.action == "retire-after-close"
            if post_close and not off_session(now):
                return 0
            if not real_dir(root / "run"):
                raise ValueError("unsafe run directory")
            status = root / "run/research-retirement.json"
            if status.is_symlink():
                raise ValueError("unsafe retirement status")
            if status.exists() and now.timestamp() - status.stat().st_mtime < 900:
                return 0
            atomic_report_named(root, {"state": "RUNNING", "checked_at": now.isoformat()}, "research-retirement.json")
            try:
                report = retire_backed_up_research(root, p, now, archive_helpers(), post_close=post_close)
            except Exception as exc:
                report = {"state": "FAILED", "error": str(exc)[:500]}
            report["checked_at"] = now.isoformat()
            atomic_report_named(root, report, "research-retirement.json")
        else:
            sweep(root, p, now)
    except (OSError, ValueError) as exc:
        print(str(exc), file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    def interrupted(signum, frame):
        raise TimeoutError("storage maintenance exceeded time budget")
    signal.signal(signal.SIGTERM, interrupted)
    sys.exit(main())
