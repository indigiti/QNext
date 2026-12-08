#!/usr/bin/env python3
"""Read-only disk inventory for the entire QNext private root (Linux)."""

import argparse
import datetime as dt
import json
import os
from pathlib import Path
import re
import stat
import sys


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
    categories, details = {}, {}
    totals = dict(allocated_bytes=0, apparent_bytes=0, files=0)
    raw = dict(files=0, allocated_bytes=0, apparent_bytes=0)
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
        nonlocal skipped_mounts, skipped_links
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
        "expired_raw_preview": {"keep_days": keep_days, "cutoff_utc": cutoff.isoformat(), **raw},
        "notice": "Metadata only; no deletion. Live files may change during scan. "
                  "Directory and file blocks counted once, excluding root, links and other mounts. "
                  "Raw preview is not a deletion authorization. Other data is not classified as disposable.",
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("private_root", type=Path)
    parser.add_argument("--keep-raw-days", type=int, default=30)
    args = parser.parse_args()
    try:
        report = inventory(args.private_root, args.keep_raw_days)
    except (OSError, ValueError) as exc:
        print(str(exc), file=sys.stderr)
        return 2
    print(json.dumps(report, indent=2))
    return 0 if report["complete"] else 1


if __name__ == "__main__":
    sys.exit(main())
