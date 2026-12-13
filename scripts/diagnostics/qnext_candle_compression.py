#!/usr/bin/env python3
"""Lossless bounded compression of closed candle days; managed cold online pass."""
from contextlib import nullcontext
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
import sys
import tempfile

MAX_BYTES = 32 * 1024 * 1024
MAX_ENTRIES = 20000
CONFIRM = "CANDLE GZIP READERS AND ROLLBACK VERIFIED"
ONE_SECOND_CONFIRM = "1S GZIP READERS INDEX AND ROLLBACK VERIFIED"


def helpers():
    path = Path(__file__).with_name("qnext-research-archive")
    if not path.exists():
        path = Path(__file__).with_name("qnext_research_archive.py")
    return runpy.run_path(str(path))


def enabled(root, h):
    marker = root / "config/candle-compression-enabled"
    if not marker.exists() or marker.is_symlink() or marker.parent.is_symlink():
        return False
    with h["regular_open"](marker) as handle:
        return handle.read(128).decode("utf-8").strip() == CONFIRM


def one_second_enabled(root, h):
    marker = root / "config/candle-1s-compression-enabled"
    if marker.is_symlink() or marker.parent.is_symlink():
        raise ValueError("unsafe 1s compression marker")
    if not marker.exists():
        return False
    with h["regular_open"](marker) as handle:
        return handle.read(128).decode("utf-8").strip() == ONE_SECOND_CONFIRM


def managed_enabled(root, h):
    marker = root / "config/canonical-candles-permanent"
    if marker.parent.is_symlink() or marker.is_symlink() or not marker.is_file():
        return False
    if os.path.lexists(root / "config/candle-compression-disabled"):
        return False
    with h["regular_open"](marker) as handle:
        return handle.read(129).strip() == b"PERMANENT CANONICAL HISTORY/1"


def retention_helpers():
    path = Path(__file__).with_name("qnext-candle-retirement")
    if not path.exists():
        path = Path(__file__).with_name("qnext_candle_retirement.py")
    return runpy.run_path(str(path))


def eligible_days(root, now, h, managed=False, online=False):
    market = root / "storage/market"
    if not market.is_dir() or market.is_symlink() or market.parent.is_symlink():
        return []
    device = root.stat().st_dev
    result = []
    entries = 0
    frames = ("1s", "5s", "1m") if one_second_enabled(root, h) else ("5s", "1m")
    if managed:
        frames += ("10s", "15s", "30s", "45s", "2m", "3m", "5m", "10m",
                   "15m", "30m", "45m", "1h", "2h", "3h", "4h")
    for symbol in market.iterdir():
        if symbol.is_symlink() or not symbol.is_dir() or symbol.stat().st_dev != device:
            continue
        if not re.fullmatch(r"[A-Za-z0-9_.+-]{1,80}", symbol.name):
            continue
        for tf in frames:
            lane = symbol / tf
            if lane.is_symlink() or not lane.is_dir() or lane.stat().st_dev != device:
                continue
            for year in lane.iterdir():
                if not re.fullmatch(r"\d{4}", year.name) or year.is_symlink() or not year.is_dir() or year.stat().st_dev != device:
                    continue
                for month in year.iterdir():
                    if not re.fullmatch(r"\d{2}", month.name) or month.is_symlink() or not month.is_dir() or month.stat().st_dev != device:
                        continue
                    for source in month.iterdir():
                        entries += 1
                        if entries > MAX_ENTRIES:
                            raise ValueError("canonical scan exceeds entry budget")
                        if not re.fullmatch(r"\d{4}-\d{2}-\d{2}\.jsonl", source.name):
                            continue
                        try:
                            date = dt.date.fromisoformat(source.name[:-6])
                            if date.strftime("%Y/%m") != year.name + "/" + month.name:
                                continue
                            if online and (now.date() - date).days < 30:
                                continue
                            info = h["eligible"](source, date, now)
                        except (ValueError, OSError):
                            continue
                        # Retired reference/repair combinations are handled by the
                        # retirement worker, not this standalone compression pass.
                        if os.path.lexists(str(source) + ".ref"):
                            continue
                        if info.st_dev == device and 0 < info.st_size <= MAX_BYTES:
                            result.append((date, source))
    return sorted(result)


def bounded_archive_digest(archive, h, limit):
    digest = hashlib.sha256()
    size = 0
    with h["regular_open"](archive) as packed:
        with gzip.GzipFile(fileobj=packed) as decoded:
            while chunk := decoded.read(min(1024 * 1024, limit + 1 - size)):
                size += len(chunk)
                if size > limit:
                    return None
                digest.update(chunk)
    return digest.hexdigest(), size


def compress_day(source, h, before_remove=None):
    before = source.lstat()
    if not stat.S_ISREG(before.st_mode) or before.st_nlink != 1 or not 0 < before.st_size <= MAX_BYTES:
        raise ValueError("invalid canonical source")
    archive = source.with_name(source.name + ".gz")
    with h["regular_open"](source) as original:
        fingerprint = h["identity"](os.fstat(original.fileno()))
        if fingerprint != h["identity"](before):
            raise ValueError("source changed before opening")
        if archive.exists() or archive.is_symlink():
            # A crash after publishing may leave identical copies. An actual
            # later correction overlay must never be removed here.
            expected = h["digest"](original)
            archived = archive.lstat()
            if not stat.S_ISREG(archived.st_mode) or archived.st_nlink != 1 or not 0 < archived.st_size <= MAX_BYTES:
                raise ValueError("unsafe existing compressed history")
            if bounded_archive_digest(archive, h, expected[1]) != expected:
                return {"state": "CORRECTION_OVERLAY_RETAINED"}
        else:
            fd, name = tempfile.mkstemp(prefix=".candle-gzip-", dir=source.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "wb") as output:
                    with gzip.GzipFile(filename="", mode="wb", fileobj=output, compresslevel=6, mtime=0) as packed:
                        expected = h["digest"](original, packed)
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                if h["archive_digest"](temp) != expected:
                    raise ValueError("compressed history checksum mismatch")
                if temp.stat().st_blocks >= before.st_blocks:
                    return {"state": "NO_SPACE_SAVINGS"}
                h["stable"](source, original, fingerprint)
                h["publish_no_replace"](temp, archive)
                archived = archive.lstat()
            finally:
                temp.unlink(missing_ok=True)
        saved = before.st_blocks * 512 - archive.stat().st_blocks * 512
        if saved <= 0:
            return {"state": "NO_SPACE_SAVINGS"}
        if before_remove is not None:
            before_remove()
        h["stable"](source, original, fingerprint)
        if h["identity"](archive.lstat()) != h["identity"](archived):
            raise ValueError("compressed history changed before source retirement")
        source.unlink()
        h["sync_directory"](source.parent)
        return {"state": "COMPRESSED", "sha256": expected[0], "source_bytes": expected[1],
                "reclaimed_bytes": saved}


def sweep(root, now, h, cursor="", managed=False, online=False):
    if online and not managed:
        raise ValueError("online compression requires managed permanent policy")
    if not (managed_enabled(root, h) if managed else enabled(root, h)):
        return {"state": "READER_CERTIFICATION_REQUIRED"}
    locks = retention_helpers() if online else None

    def guard():
        if managed and not managed_enabled(root, h):
            raise ValueError("managed compression policy changed")
        if online:
            locks["online_history_guard"](root, h)
        else:
            h["check_offline"](root / "run")

    guard()
    # Discover outside the cold reader lock. One bounded file per pass;
    # current/young days never enter the online maintenance path.
    rows = sorted((str(source.relative_to(root)), source, date)
                  for date, source in eligible_days(root, now, h, managed, online)
                  if managed or not os.path.lexists(str(source) + ".gz"))
    if not rows:
        return {"state": "NO_ELIGIBLE_DATA", "cursor": ""}
    key, source, date = next((row for row in rows if row[0] > cursor), rows[0])
    with os.fdopen(os.open(root / "run/storage-days.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK, 0o640), "r+") as lock:
        info = os.fstat(lock.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise ValueError("unsafe storage maintenance lock")
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        with locks["history_cleanup_lock"](root) if online else nullcontext():
            guard()
            h["eligible"](source, date, now)
            if source.resolve(strict=True) != source or os.path.lexists(str(source) + ".ref"):
                raise ValueError("compression partition changed")
            if online and (now.date() - date).days < 30:
                raise ValueError("compression partition is not cold")
            free = os.statvfs(source.parent)
            if free.f_bavail * free.f_frsize < source.stat().st_size + 1024**3:
                return {"state": "LOW_FREE_SPACE", "cursor": key}
            report = compress_day(source, h, before_remove=guard)
            return {**report, "file": key, "cursor": key}


def main():
    root = Path(sys.argv[1])
    flags = sys.argv[2:]
    if flags not in ([], ["--managed"], ["--managed", "--online"]):
        raise ValueError("unsupported compression mode")
    managed = "--managed" in flags
    online = "--online" in flags
    if root.is_symlink() or root.resolve(strict=True) == Path("/"):
        raise ValueError("unsafe private root")
    root = root.resolve(strict=True)
    h = helpers()
    run = h["safe_directory"](root, ("run",))
    status = run / "candle-compression.json"
    if status.is_symlink():
        raise ValueError("unsafe status file")
    now = dt.datetime.now(dt.timezone.utc)
    if status.exists() and now.timestamp() - status.stat().st_mtime < 900:
        return
    cursor = ""
    if status.exists():
        with h["regular_open"](status) as handle:
            previous = json.loads(handle.read(65536))
        if isinstance(previous, dict) and isinstance(previous.get("cursor"), str):
            cursor = previous["cursor"]
    try:
        report = sweep(root, now, h, cursor, managed, online)
    except (OSError, ValueError) as exc:
        report = {"state": "FAILED", "error": str(exc)[:500]}
    report["checked_at"] = now.isoformat()
    fd, name = tempfile.mkstemp(prefix=".candle-compression-", dir=run)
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
