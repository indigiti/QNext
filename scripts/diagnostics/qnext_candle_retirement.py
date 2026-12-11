#!/usr/bin/env python3
"""Automatically audit closed derived days; retire only parity-certified, backed-up data.

Local history references retain transparent access to the original records.
The supervisor owns the lifecycle lock and must already be stopped.
"""
import datetime as dt
import fcntl
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import stat
import subprocess
import sys
import tempfile

TARGETS = ("10s", "15s", "30s", "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h")
MAX_BYTES = 32 * 1024 * 1024
MAX_ENTRIES = 20000
CONFIRM = "CANDLE RETIREMENT READERS BACKUP AND ROLLBACK VERIFIED"
ONE_SECOND_CONFIRM = "1S COLD ARCHIVE AND RESTORE VERIFIED"


def helpers():
    path = Path(__file__).with_name("qnext-research-archive")
    if not path.exists():
        path = Path(__file__).with_name("qnext_research_archive.py")
    return runpy.run_path(str(path))


def read_small(path, h, limit):
    with h["regular_open"](path) as handle:
        raw = handle.read(limit + 1)
    if len(raw) > limit:
        raise ValueError("metadata exceeds bound")
    return raw


def configured(root, h):
    marker = root / "config/candle-retirement-enabled"
    if marker.parent.is_symlink() or marker.is_symlink():
        raise ValueError("unsafe certification marker")
    return marker.exists() and read_small(marker, h, 128).decode().strip() == CONFIRM


def one_second_days(root, h):
    marker = root / "config/candle-1s-retirement-enabled"
    days = root / "config/candle-1s-retention-days"
    if any(path.is_symlink() or path.parent.is_symlink() for path in (marker, days)):
        raise ValueError("unsafe 1s retention settings")
    if not marker.exists():
        return None
    if read_small(marker, h, 128).decode().strip() != ONE_SECOND_CONFIRM:
        return None
    value = read_small(days, h, 32).decode().strip() if days.exists() else "30"
    if value not in ("7", "30", "90"):
        raise ValueError("1s retention days must be 7, 30 or 90")
    return int(value)


def kept_days(root, h):
    path = root / "config/storage-kept-days.json"
    if path.parent.is_symlink() or path.is_symlink():
        raise ValueError("unsafe kept-days manifest")
    if not path.exists():
        return set()
    data = json.loads(read_small(path, h, 1024 * 1024))
    if not isinstance(data, dict) or data.get("schema") != "QNEXT.STORAGE.KEEP/1" or not isinstance(data.get("kept"), list):
        raise ValueError("invalid kept-days manifest")
    return {(entry["symbol"], entry["date"]) for entry in data["kept"]
            if isinstance(entry, dict) and isinstance(entry.get("symbol"), str) and isinstance(entry.get("date"), str)}


def candidates(root, now, h):
    market = root / "storage/market"
    if not market.is_dir() or market.is_symlink() or market.parent.is_symlink():
        return []
    device = root.stat().st_dev
    pins = kept_days(root, h)
    seconds = one_second_days(root, h)
    targets = TARGETS + (("1s",) if seconds is not None else ())
    rows = []
    entries = 0

    def dirs(parent, pattern):
        nonlocal entries
        for path in parent.iterdir():
            entries += 1
            if entries > MAX_ENTRIES:
                raise ValueError("retirement scan exceeds entry budget")
            if re.fullmatch(pattern, path.name) and not path.is_symlink() and path.is_dir() and path.stat().st_dev == device:
                yield path

    for symbol in dirs(market, r"(?:NSE_|BSE_|QNEXT_)[A-Za-z0-9_.+-]{1,75}"):
        for target in targets:
            lane = symbol / target
            if lane.is_symlink() or not lane.is_dir() or lane.stat().st_dev != device:
                continue
            for year in dirs(lane, r"\d{4}"):
                for month in dirs(year, r"\d{2}"):
                    for source in month.iterdir():
                        entries += 1
                        if entries > MAX_ENTRIES:
                            raise ValueError("retirement scan exceeds entry budget")
                        if not re.fullmatch(r"\d{4}-\d{2}-\d{2}\.jsonl", source.name):
                            continue
                        try:
                            date = dt.date.fromisoformat(source.name[:-6])
                            if date.strftime("%Y/%m") != year.name + "/" + month.name or (symbol.name, date.isoformat()) in pins:
                                continue
                            if target == "1s" and date >= now.date() - dt.timedelta(days=seconds - 1):
                                continue
                            info = h["eligible"](source, date, now)
                        except (OSError, ValueError):
                            continue
                        if info.st_dev != device or not 0 < info.st_size <= MAX_BYTES or info.st_blocks * 512 <= 4096:
                            continue
                        if any(os.path.lexists(str(source) + suffix) for suffix in (".gz", ".ref")):
                            continue
                        rows.append((str(source.relative_to(root)), source, date))
    return sorted(rows)


def certify(root, binary, source, date, h):
    with h["regular_open"](source) as handle:
        record = json.loads(handle.readline(1024 * 1024))
    relative = source.relative_to(root / "storage/market")
    symbol, target = relative.parts[:2]
    instrument = record.get("instrument_id")
    if not isinstance(instrument, str) or len(instrument) > 128 or instrument.replace(":", "_").replace("/", "_").replace("\\", "_") != symbol or record.get("timeframe") != target:
        raise ValueError("history identity mismatch")
    source_tfs = ("5s", "1m") if target == "1s" else ("5s" if target.endswith("s") else "1m",)
    for source_tf in source_tfs:
        canonical = root / "storage/market" / symbol / source_tf / relative.parts[2] / relative.parts[3] / source.name
        total = 0
        for part in (canonical, Path(str(canonical) + ".gz")):
            if not os.path.lexists(part):
                continue
            info = part.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_dev != root.stat().st_dev or part.resolve(strict=True) != part:
                raise ValueError("unsafe canonical source")
            total += info.st_size
        if total <= 0 or total > MAX_BYTES or os.path.lexists(str(canonical) + ".ref"):
            return {"retire_eligible": False, "reason": "canonical source missing or exceeds bound"}
    proc = subprocess.run([str(binary), "--certify-history-day", str(root / "storage"), instrument, target, date.isoformat()],
                          capture_output=True, text=True, timeout=10, check=True)
    result = json.loads(proc.stdout)
    if not isinstance(result, dict):
        raise ValueError("invalid certification result")
    return result


def backup_path(root, source, h):
    config = root / "config/candle-backup-root"
    if config.parent.is_symlink():
        raise ValueError("unsafe backup configuration")
    base = Path(read_small(config, h, 4096).decode().strip())
    if not base.is_absolute() or base == Path("/") or base.resolve(strict=True) != base or not base.is_dir() or base.stat().st_dev == root.stat().st_dev:
        raise ValueError("candle backup must be a separate mounted filesystem")
    relative = source.relative_to(root / "storage/market")
    parent = h["safe_directory"](base, ("market", *relative.parts[:-1]), create=True)
    if parent.stat().st_dev != base.stat().st_dev:
        raise ValueError("unexpected backup mount boundary")
    return parent / (source.name + ".gz")


def retire(root, source, before, audit, h):
    bars_sha = audit.get("bars_sha256")
    canonical_exact = audit.get("canonical_exact")
    if not isinstance(bars_sha, str) or not re.fullmatch(r"[a-f0-9]{64}", bars_sha) or type(canonical_exact) is not bool:
        raise ValueError("certification is missing exact Bar digest evidence")
    backup = backup_path(root, source, h)
    reference = Path(str(source) + ".ref")
    with h["regular_open"](source) as original:
        fingerprint = h["identity"](os.fstat(original.fileno()))
        if fingerprint != before:
            raise ValueError("history changed after certification")
        if os.path.lexists(backup):
            expected = h["digest"](original)
        else:
            fs = os.statvfs(backup.parent)
            if fs.f_bavail * fs.f_frsize < source.stat().st_size + 1024**3:
                raise ValueError("insufficient backup reserve")
            fd, name = tempfile.mkstemp(prefix=".candle-backup-", dir=backup.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "wb") as output:
                    with gzip.GzipFile(filename="", mode="wb", fileobj=output, compresslevel=6, mtime=0) as packed:
                        expected = h["digest"](original, packed)
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                if h["archive_digest"](temp) != expected:
                    raise ValueError("backup roundtrip mismatch")
                h["stable"](source, original, fingerprint)
                h["publish_no_replace"](temp, backup)
            finally:
                temp.unlink(missing_ok=True)
        if h["archive_digest"](backup) != expected:
            raise ValueError("existing backup differs from certified source")
        with h["regular_open"](backup) as packed:
            backup_identity = h["identity"](os.fstat(packed.fileno()))
            sha, size = h["digest"](packed)
            h["stable"](backup, packed, backup_identity)
            if not 0 < size <= MAX_BYTES:
                raise ValueError("backup exceeds reference size limit")
            fd, name = tempfile.mkstemp(prefix=".candle-ref-", dir=source.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "w") as output:
                    json.dump({"schema": "QNEXT.HISTORY.RETIRED/1", "sha256": sha, "bytes": size,
                               "bars_sha256": bars_sha, "canonical_exact": canonical_exact}, output)
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                savings = source.stat().st_blocks * 512 - temp.stat().st_blocks * 512
                if savings <= 0:
                    return {"state": "NO_LOCAL_SAVINGS"}
                h["check_offline"](root / "run")
                h["stable"](source, original, fingerprint)
                h["stable"](backup, packed, backup_identity)
                h["publish_no_replace"](temp, reference)
                h["stable"](source, original, fingerprint)
                source.unlink()
                h["sync_directory"](source.parent)
            finally:
                temp.unlink(missing_ok=True)
    return {"state": "RETIRED_WITH_VERIFIED_BACKUP", "reclaimed_bytes": savings,
            "archive_bytes": size, "sha256": sha}


def sweep(root, binary, now, cursor, h):
    h["check_offline"](root / "run")
    with os.fdopen(os.open(root / "run/storage-days.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        rows = candidates(root, now, h)
        if not rows:
            return {"state": "NO_ELIGIBLE_DATA", "cursor": ""}
        key, source, date = next((row for row in rows if row[0] > cursor), rows[0])
        report = {"state": "AUDIT_FAILED", "cursor": key, "candidate": key, "reclaimed_bytes": 0}
        try:
            before = h["identity"](source.lstat())
            audit = certify(root, binary, source, date, h)
            report["certification"] = audit
            if audit.get("retire_eligible") is not True:
                report["state"] = "PARITY_NOT_CERTIFIED"
            elif not configured(root, h):
                report["state"] = "PARITY_CERTIFIED_AWAITING_BACKUP_GATE"
            elif source.relative_to(root / "storage/market").parts[1] == "1s":
                days = one_second_days(root, h)
                if days is None or date >= now.date() - dt.timedelta(days=days - 1) or audit.get("canonical_exact") is not False:
                    report["state"] = "1S_ARCHIVE_GATE_BLOCKED"
                else:
                    report.update(retire(root, source, before, audit, h))
            else:
                report.update(retire(root, source, before, audit, h))
        except (OSError, ValueError, subprocess.SubprocessError) as exc:
            report["error"] = str(exc)[:500]
        return report


def restore_day(root, relative, h):
    """Restore original base followed by later local corrections, offline."""
    relative = Path(relative)
    parts = relative.parts
    if (len(parts) != 7 or parts[:2] != ("storage", "market")
            or not re.fullmatch(r"(?:NSE_|BSE_|QNEXT_)[A-Za-z0-9_.+-]{1,75}", parts[2])
            or parts[3] not in TARGETS + ("1s",) or not re.fullmatch(r"\d{4}", parts[4])
            or not re.fullmatch(r"\d{2}", parts[5])
            or not re.fullmatch(r"\d{4}-\d{2}-\d{2}\.jsonl", parts[6])):
        raise ValueError("expected exact relative derived-day JSONL path")
    date = dt.date.fromisoformat(parts[6][:-6])
    if date.strftime("%Y/%m") != parts[4] + "/" + parts[5]:
        raise ValueError("date/path mismatch")
    parent = h["safe_directory"](root, parts[:-1])
    source = parent / parts[-1]
    reference = Path(str(source) + ".ref")
    h["check_offline"](root / "run")
    with os.fdopen(os.open(root / "run/storage-days.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if os.path.lexists(str(source) + ".gz"):
            raise ValueError("unexpected local gzip base; manual review required")
        ref_info = h["identity"](reference.lstat())
        ref = json.loads(read_small(reference, h, 4096))
        if not isinstance(ref, dict) or ref.get("schema") != "QNEXT.HISTORY.RETIRED/1":
            raise ValueError("invalid retired reference")
        backup = backup_path(root, source, h)
        with h["regular_open"](backup) as packed:
            backup_info = h["identity"](os.fstat(packed.fileno()))
            sha, size = h["digest"](packed)
            if sha != ref.get("sha256") or size != ref.get("bytes"):
                raise ValueError("backup checksum mismatch")
            packed.seek(0)
            overlay_exists = os.path.lexists(source)
            overlay_info = h["identity"](source.lstat()) if overlay_exists else None
            fd, name = tempfile.mkstemp(prefix=".candle-restore-", dir=parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "wb") as output:
                    with gzip.GzipFile(fileobj=packed) as decoded:
                        base_sha, base_size = h["digest"](decoded, output)
                    if overlay_exists:
                        with h["regular_open"](source) as overlay:
                            h["stable"](source, overlay, overlay_info)
                            # If a previous restore published its base but
                            # crashed before unlinking the reference, avoid
                            # appending a duplicate base on retry.
                            remaining = base_size
                            prefix = hashlib.sha256()
                            while remaining:
                                chunk = overlay.read(min(1024 * 1024, remaining))
                                if not chunk:
                                    break
                                prefix.update(chunk)
                                remaining -= len(chunk)
                            if remaining or prefix.hexdigest() != base_sha:
                                overlay.seek(0)
                            h["digest"](overlay, output)
                            h["stable"](source, overlay, overlay_info)
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                h["check_offline"](root / "run")
                h["stable"](backup, packed, backup_info)
                if h["identity"](reference.lstat()) != ref_info:
                    raise ValueError("reference changed during restore")
                if overlay_exists:
                    if h["identity"](source.lstat()) != overlay_info:
                        raise ValueError("overlay changed during restore")
                    os.replace(temp, source)
                    h["sync_directory"](parent)
                else:
                    h["publish_no_replace"](temp, source)
                reference.unlink()
                h["sync_directory"](parent)
            finally:
                temp.unlink(missing_ok=True)
    return {"state": "RESTORED", "file": str(relative)}


def main():
    root, binary = Path(sys.argv[1]), Path(sys.argv[2])
    if root.is_symlink() or root.resolve(strict=True) == Path("/"):
        raise ValueError("unsafe private root")
    root = root.resolve(strict=True)
    h = helpers()
    if str(binary) == "--restore-day":
        print(json.dumps(restore_day(root, sys.argv[3], h)))
        return
    run = h["safe_directory"](root, ("run",))
    status = run / "candle-retirement.json"
    if status.is_symlink():
        raise ValueError("unsafe status file")
    now = dt.datetime.now(dt.timezone.utc)
    previous = {}
    if status.exists():
        if now.timestamp() - status.stat().st_mtime < 900:
            return
        previous = json.loads(read_small(status, h, 65536))
    cursor = previous.get("cursor", "") if isinstance(previous, dict) else ""
    try:
        report = sweep(root, binary, now, cursor, h)
    except (OSError, ValueError) as exc:
        report = {"state": "FAILED", "error": str(exc)[:500], "cursor": cursor}
    report["checked_at"] = now.isoformat()
    fd, name = tempfile.mkstemp(prefix=".candle-retirement-", dir=run)
    try:
        with os.fdopen(fd, "w") as output:
            json.dump(report, output)
            output.flush()
            os.fchmod(output.fileno(), 0o640)
            os.fsync(output.fileno())
        os.replace(name, status)
    finally:
        Path(name).unlink(missing_ok=True)


if __name__ == "__main__":
    main()
