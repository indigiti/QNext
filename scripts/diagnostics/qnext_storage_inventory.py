#!/usr/bin/env python3
"""Read-only disk inventory for the entire QNext private root (Linux)."""

import argparse
import fcntl
import datetime as dt
import json
import os
from pathlib import Path
import re
import stat
import sys
import tempfile


def inventory(root, keep_days=30, now=None):
    if not 1 <= keep_days <= 3650:
        raise ValueError("keep_days must be between 1 and 3650")
    root = Path(root).absolute()
    if root.is_symlink() or root.resolve() == Path("/"):
        raise ValueError("supply a real QNext private directory, not / or a symlink")
    root = root.resolve(strict=True)
    base = root.stat()
    if not stat.S_ISDIR(base.st_mode):
        raise ValueError("root must be a directory")
    now = now or dt.datetime.now(dt.timezone.utc)
    cutoff = now.date() - dt.timedelta(days=keep_days - 1)
    categories, details, frames, research = {}, {}, {}, {}
    totals = dict(allocated_bytes=0, apparent_bytes=0, files=0)
    raw = dict(files=0, allocated_bytes=0, apparent_bytes=0)
    dated = {}
    undated = 0
    errors = []
    error_count = 0
    skipped_mounts = 0
    skipped_links = 0
    linked = set()

    def record_error(path, exc):
        nonlocal error_count
        error_count += 1
        if len(errors) < 20:
            errors.append({"path": str(path.relative_to(root)), "error": str(exc)})

    def accumulate(bucket, size, blocks, count):
        bucket["allocated_bytes"] += blocks
        bucket["apparent_bytes"] += size
        bucket["files"] += count

    def group(table, key, size, blocks, count):
        bucket = table.setdefault(key, dict(allocated_bytes=0, apparent_bytes=0, files=0))
        accumulate(bucket, size, blocks, count)

    def scan(path):
        nonlocal skipped_mounts, skipped_links, undated
        try:
            with os.scandir(path) as entries:
                for entry in entries:
                    child = Path(entry.path)
                    try:
                        info = entry.stat(follow_symlinks=False)
                    except OSError as exc:
                        record_error(child, exc)
                        continue
                    if stat.S_ISLNK(info.st_mode):
                        skipped_links += 1
                        continue
                    if info.st_dev != base.st_dev:
                        skipped_mounts += 1
                        continue
                    directory = stat.S_ISDIR(info.st_mode)
                    if not directory and not stat.S_ISREG(info.st_mode):
                        continue
                    if not directory and info.st_nlink > 1:
                        identity = (info.st_dev, info.st_ino)
                        if identity in linked:
                            continue
                        linked.add(identity)
                    parts = child.relative_to(root).parts
                    size, blocks = info.st_size, info.st_blocks * 512
                    count = int(not directory)
                    accumulate(totals, size, blocks, count)
                    group(categories, parts[0], size, blocks, count)
                    group(details, "/".join(parts[:2]), size, blocks, count)
                    if not directory and parts[:2] == ("storage", "research"):
                        group(research, "/".join(parts[2:4]), size, blocks, count)
                    if not directory and len(parts) >= 5 and parts[:2] == ("storage", "market"):
                        group(frames, parts[3], size, blocks, count)
                    if not directory and parts[:1] == ("storage",):
                        # Only known partition schemas; never infer dates from mtime.
                        kind = None
                        if len(parts) == 7 and parts[1] == "market":
                            kind = "core" if parts[3] in ("1s", "5s", "1m") else "derived"
                        elif len(parts) == 6 and parts[1] == "raw":
                            kind = "raw"
                        elif len(parts) == 7 and parts[1] in ("research", "research-archive"):
                            kind = ("archive" if parts[1] == "research-archive" else
                                    "options" if parts[2:4] in (("options", "1s"), ("options", "15s")) else
                                    "recovery" if parts[2:4] == ("synthetic", "1s") else None)
                        match = re.fullmatch(r"(\d{4}-\d{2}-\d{2})\.jsonl(?:\.gz|\.ref)?", parts[-1])
                        try:
                            day = dt.date.fromisoformat(match[1]) if kind and match else None
                        except ValueError:
                            day = None
                        if day and 2000 <= day.year <= 2100 and parts[-3:-1] == (f"{day.year:04d}", f"{day.month:02d}"):
                            row = dated.setdefault(day.isoformat(), {})
                            row[kind] = row.get(kind, 0) + blocks
                        else:
                            undated += blocks
                    if directory:
                        scan(child)
                    elif len(parts) == 6 and parts[:2] == ("storage", "raw"):
                        _, _, provider, year, month, filename = parts
                        if not re.fullmatch(r"[a-z0-9_-]{1,80}", provider):
                            continue
                        if not re.fullmatch(r"\d{4}-\d{2}-\d{2}\.jsonl", filename):
                            continue
                        try:
                            day = dt.date.fromisoformat(filename[:-6])
                        except ValueError:
                            continue
                        if (2000 <= day.year <= 2100
                                and year == f"{day.year:04d}" and month == f"{day.month:02d}"
                                and day < cutoff and now.timestamp() - info.st_mtime >= 86400
                                and info.st_nlink == 1):
                            accumulate(raw, size, blocks, 1)
        except OSError as exc:
            record_error(path, exc)

    scan(root)
    fs = os.statvfs(root)
    return {
        "schema": "QNEXT.STORAGE.INVENTORY/1",
        "checked_at": now.isoformat(),
        "root": str(root),
        "complete": error_count == 0 and skipped_mounts == 0,
        "errors": errors,
        "error_count": error_count,
        "skipped_mounts": skipped_mounts,
        "skipped_symlinks": skipped_links,
        "filesystem_total_bytes": fs.f_blocks * fs.f_frsize,
        "filesystem_available_bytes": fs.f_bavail * fs.f_frsize,
        "total": totals,
        "categories": sorted(categories.items(), key=lambda row: -row[1]["allocated_bytes"]),
        "depth_two": sorted(details.items(), key=lambda row: -row[1]["allocated_bytes"]),
        "market_timeframes": sorted(frames.items()),
        "research_datasets": sorted(research.items(), key=lambda row: -row[1]["allocated_bytes"]),
        "dated_market_data": sorted(dated.items(), reverse=True)[:3660],
        "dated_market_data_truncated": len(dated) > 3660,
        "undated_storage_allocated_bytes": undated,
        "candle_cutoff_30d_utc": (now.date() - dt.timedelta(days=29)).isoformat(),
        "expired_raw_preview": {"keep_days": keep_days, "cutoff_utc": cutoff.isoformat(), **raw},
        "notice": "Metadata only; no deletion. Live files may change during scan. "
                  "Directory and file blocks counted once, excluding root, links and other mounts. "
                  "Raw preview is not a deletion authorization. Other data is not classified as disposable.",
    }



def refresh_cache(root, keep_days=30):
    root = Path(root).resolve(strict=True)
    if root == Path("/"):
        raise ValueError("invalid private root")
    run = root / "run"
    if run.is_symlink() or not run.is_dir():
        raise ValueError("run must be a real directory")
    cache = run / "storage-inventory.json"
    lock = run / "storage-inventory.lock"
    with os.fdopen(os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as handle:
        try:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return 0
        now = dt.datetime.now(dt.timezone.utc)
        handle.seek(0)
        try:
            last = float(handle.read(64))
        except ValueError:
            last = 0
        # A completed deletion makes cached allocation obsolete. Read only
        # small worker metadata; still coalesce refreshes to one per minute.
        removed_at = 0
        manual = run / "storage-manual-remove.json"
        if not manual.is_symlink() and manual.is_file():
            try:
                with manual.open("rb") as source:
                    raw = source.read(8193)
                if len(raw) <= 8192:
                    report = json.loads(raw)
                    if report.get("schema") == "QNEXT.STORAGE.MANUAL_REMOVE/1":
                        removed_at = dt.datetime.fromisoformat(report.get("last_removal_at", "")).timestamp()
            except (OSError, ValueError, TypeError, AttributeError):
                pass
        recent_cleanup = last < removed_at <= now.timestamp()
        if 0 <= now.timestamp() - last < (60 if recent_cleanup else 900):
            return 0
        handle.seek(0)
        handle.truncate()
        handle.write(str(now.timestamp()))
        handle.flush()
        report = inventory(root, keep_days, now)
        fd, temporary = tempfile.mkstemp(prefix=".storage-inventory-", dir=run)
        try:
            with os.fdopen(fd, "w") as output:
                json.dump(report, output)
                output.flush()
                os.fchmod(output.fileno(), 0o640)
            os.replace(temporary, cache)
        finally:
            if os.path.exists(temporary):
                os.unlink(temporary)
        return 0 if report["complete"] else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("private_root", type=Path)
    parser.add_argument("--keep-raw-days", type=int, default=30)
    parser.add_argument("--refresh-cache", action="store_true")
    args = parser.parse_args()
    try:
        if args.refresh_cache:
            return refresh_cache(args.private_root, args.keep_raw_days)
        report = inventory(args.private_root, args.keep_raw_days)
    except (OSError, ValueError) as exc:
        print(str(exc), file=sys.stderr)
        return 2
    print(json.dumps(report, indent=2))
    return 0 if report["complete"] else 1


if __name__ == "__main__":
    sys.exit(main())
