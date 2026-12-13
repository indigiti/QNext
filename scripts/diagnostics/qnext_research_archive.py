#!/usr/bin/env python3
"""Offline reversible archive of option snapshots or explicitly selected raw days.
Never touches canonical candles, synthetic recovery or volume ledgers.
Retirement requires verified archive and explicit offline confirmation.
"""
import argparse
import datetime as dt
import fcntl
import gzip
import hashlib
import json
import os
import re
from pathlib import Path
import stat
import sys
import tempfile

CHUNK = 1024 * 1024
MIN_AGE = 7


def safe_directory(base, parts, create=False):
    path = base
    for part in parts:
        path = path / part
        if create:
            path.mkdir(mode=0o750, exist_ok=True)
        if path.is_symlink() or not path.is_dir():
            raise ValueError("unsafe or missing directory: " + str(path))
    return path


def paths(root, interval, day, create_archive=False):
    if interval not in ("1s", "15s"):
        raise ValueError("only option research 1s or 15s may be archived")
    date = dt.date.fromisoformat(day)
    if day != date.isoformat() or not 2000 <= date.year <= 2100:
        raise ValueError("invalid UTC date")
    root = Path(root).absolute()
    if root.is_symlink() or root.resolve(strict=True) == Path("/"):
        raise ValueError("invalid private root")
    root = root.resolve(strict=True)
    suffix = (interval, date.strftime("%Y"), date.strftime("%m"))
    active = safe_directory(root, ("storage", "research", "options") + suffix,
                            create=False)
    # Separate archive tree avoids accidental discovery by active JSONL readers.
    archive_parts = ("storage", "research-archive", "options") + suffix
    archive = root.joinpath(*archive_parts)
    if create_archive or archive.exists():
        archive = safe_directory(root, archive_parts, create=create_archive)
    return active / (day + ".jsonl"), archive / (day + ".jsonl.gz"), date


def option_backup_path(root, interval, day, create=False):
    if interval not in ("1s", "15s"):
        raise ValueError("only optional option research is supported")
    date = dt.date.fromisoformat(day)
    if date.isoformat() != day or not 2000 <= date.year <= 2100:
        raise ValueError("invalid UTC date")
    root = Path(root)
    config = safe_directory(root, ("config",))
    with regular_open(config / "research-backup-root") as handle:
        raw = handle.read(4097)
    if len(raw) > 4096:
        raise ValueError("backup path exceeds bound")
    base = Path(raw.decode().strip())
    if (not base.is_absolute() or base == Path("/") or base.resolve(strict=True) != base
            or not base.is_dir() or base.stat().st_dev == root.stat().st_dev):
        raise ValueError("research backup requires a dedicated separate mounted filesystem")
    parts = ("options", interval, date.strftime("%Y"), date.strftime("%m"))
    parent = safe_directory(base, parts, create=create)
    if parent.stat().st_dev != base.stat().st_dev:
        raise ValueError("unexpected backup mount boundary")
    return parent / (day + ".jsonl.gz")


def raw_paths(root, provider, day, create_archive=False):
    if not re.fullmatch(r"[a-z0-9_-]{1,80}", provider):
        raise ValueError("invalid raw provider")
    date = dt.date.fromisoformat(day)
    if day != date.isoformat() or not 2000 <= date.year <= 2100:
        raise ValueError("invalid UTC date")
    root = Path(root).absolute()
    if root.resolve(strict=True) != root or root == Path("/"):
        raise ValueError("unsafe private root")
    suffix = (provider, date.strftime("%Y"), date.strftime("%m"))
    active = safe_directory(root, ("storage", "raw") + suffix)
    config = safe_directory(root, ("config",))
    with regular_open(config / "raw-backup-root") as handle:
        raw = handle.read(4097)
    if len(raw) > 4096:
        raise ValueError("backup path exceeds bound")
    base = Path(raw.decode().strip())
    if (not base.is_absolute() or base == Path("/") or base.resolve(strict=True) != base
            or not base.is_dir() or base.stat().st_dev == active.stat().st_dev):
        raise ValueError("raw backup must be a separate mounted filesystem")
    archive = base.joinpath("raw", *suffix)
    if create_archive or archive.exists() or archive.is_symlink():
        archive = safe_directory(base, ("raw",) + suffix, create=create_archive)
    if archive.exists() and archive.stat().st_dev != base.stat().st_dev:
        raise ValueError("unexpected raw backup mount boundary")
    return active / (day + ".jsonl"), archive / (day + ".jsonl.gz"), date


def raw_retirement_receipt(root, provider, day, expected):
    config = safe_directory(Path(root), ("config",))
    with regular_open(config / "raw-retirement-enabled") as gate:
        if gate.read(128).strip() != b"RAW RESTORE AND OFFLINE DEPENDENCIES VERIFIED":
            raise ValueError("raw retirement certification required")
    directory = safe_directory(config, ("raw-retirement-certificates", provider))
    with regular_open(directory / (day + ".json")) as handle:
        raw = handle.read(4097)
    if len(raw) > 4096:
        raise ValueError("raw retirement certificate exceeds bound")
    receipt = json.loads(raw)
    if receipt != {"schema": "QNEXT.RAW.RETIREMENT/1", "provider": provider,
                   "utc_day": day, "sha256": expected[0], "source_bytes": expected[1],
                   "offline_dependencies_verified": True, "restore_verified": True}:
        raise ValueError("raw retirement certificate does not match exact source")


def regular_open(path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    file = os.fdopen(fd, "rb")
    info = os.fstat(file.fileno())
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        file.close()
        raise ValueError("expected an unlinked-to regular file")
    return file


def identity(info):
    return (info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns, info.st_ctime_ns)


def digest(file, output=None):
    h = hashlib.sha256()
    size = 0
    while chunk := file.read(CHUNK):
        h.update(chunk)
        size += len(chunk)
        if output is not None:
            output.write(chunk)
    return h.hexdigest(), size


def archive_digest(path):
    with regular_open(path) as compressed:
        with gzip.GzipFile(fileobj=compressed) as decoded:
            return digest(decoded)


def manifest_path(archive):
    return archive.with_name(archive.name + ".sha256.json")


def manifest_digest(archive):
    with regular_open(manifest_path(archive)) as source:
        data = json.loads(source.read(4096))
    value = data.get("sha256")
    size = data.get("source_bytes")
    if (not isinstance(value, str) or len(value) != 64
            or any(ch not in "0123456789abcdef" for ch in value)
            or type(size) is not int or size < 0):
        raise ValueError("invalid archive checksum manifest")
    return value, size


def publish_manifest(archive, expected):
    fd, name = tempfile.mkstemp(prefix=".checksum-", dir=archive.parent)
    temp = Path(name)
    try:
        with os.fdopen(fd, "w") as output:
            json.dump({"sha256": expected[0], "source_bytes": expected[1]}, output)
            output.flush()
            os.fchmod(output.fileno(), 0o640)
            os.fsync(output.fileno())
        publish_no_replace(temp, manifest_path(archive))
    finally:
        temp.unlink(missing_ok=True)


def stable(source, file, before):
    if identity(os.fstat(file.fileno())) != before or identity(source.lstat()) != before:
        raise ValueError("source changed during operation; no retirement allowed")


def eligible(source, date, now):
    info = source.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise ValueError("unsafe source file")
    if (now.date() - date).days < MIN_AGE or now.timestamp() - info.st_mtime < 86400:
        raise ValueError("only closed days at least seven UTC days old and idle for 24h")
    return info


def sync_directory(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def publish_no_replace(temp, dest):
    # Atomic no-clobber publish; existing archives/restores are never overwritten.
    os.link(temp, dest, follow_symlinks=False)
    temp.unlink()
    sync_directory(dest.parent)


def operation(root, interval, day, action, confirmed=False, now=None, before_retire=None,
              raw_provider=None, option_backup=None):
    now = now or dt.datetime.now(dt.timezone.utc)
    if raw_provider is not None and option_backup is not None:
        raise ValueError("ambiguous archive target")
    source, archive, date = (paths(root, interval, day, create_archive=action == "archive" and option_backup is None)
                             if raw_provider is None else raw_paths(root, raw_provider, day, action == "archive"))
    if option_backup is not None:
        archive = option_backup
        if action == "retire" and before_retire is None:
            raise ValueError("external option retirement requires the certified worker guard")
    if raw_provider is not None and action in ("retire", "restore"):
        check_offline(Path(root) / "run")
    if raw_provider is not None and action == "retire":
        if (now.date() - date).days < 30:
            raise ValueError("raw retirement requires at least 30 UTC days")
        with regular_open(Path(root) / "config/raw-retirement-enabled") as gate:
            if gate.read(128).strip() != b"RAW RESTORE AND OFFLINE DEPENDENCIES VERIFIED":
                raise ValueError("raw retirement certification required")
    if action in ("retire", "restore") and not confirmed:
        raise ValueError("offline maintenance confirmation required")
    if action == "restore":
        if source.exists() or source.is_symlink():
            raise ValueError("active file already exists")
        # Read and verify compressed contents before atomically publishing restored bytes.
        expected = manifest_digest(archive)
        if archive_digest(archive) != expected:
            raise ValueError("archive checksum mismatch")
        fd, name = tempfile.mkstemp(prefix=".restore-", dir=source.parent)
        temp = Path(name)
        try:
            with os.fdopen(fd, "wb") as output, regular_open(archive) as packed:
                with gzip.GzipFile(fileobj=packed) as decoded:
                    actual = digest(decoded, output)
                if actual != expected:
                    raise ValueError("archive changed during restoration")
                output.flush()
                os.fchmod(output.fileno(), 0o640)
                os.fsync(output.fileno())
            publish_no_replace(temp, source)
        finally:
            temp.unlink(missing_ok=True)
        return {"action": action, "sha256": expected[0], "source_bytes": expected[1]}
    before = eligible(source, date, now)
    if action == "plan":
        return {"action": action, "source_bytes": before.st_size,
                "allocated_bytes": before.st_blocks * 512, "archive_exists": archive.is_file()}
    with regular_open(source) as original:
        fingerprint = identity(os.fstat(original.fileno()))
        if fingerprint != identity(before):
            raise ValueError("source changed before opening")
        if action == "archive":
            if raw_provider is not None or option_backup is not None:
                fs = os.statvfs(archive.parent)
                if fs.f_bavail * fs.f_frsize < before.st_size + 1024**3:
                    raise ValueError("insufficient raw backup reserve" if raw_provider is not None else "insufficient external backup reserve")
            fd, name = tempfile.mkstemp(prefix=".archive-", dir=archive.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "wb") as output:
                    with gzip.GzipFile(filename="", mode="wb", fileobj=output,
                                       compresslevel=6, mtime=0) as compressed:
                        expected = digest(original, compressed)
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                if archive_digest(temp) != expected:
                    raise ValueError("archive verification failed")
                stable(source, original, fingerprint)
                publish_no_replace(temp, archive)
                publish_manifest(archive, expected)
            finally:
                temp.unlink(missing_ok=True)
        else:
            if option_backup is not None:
                backup_identity = identity(archive.lstat())
                manifest_identity = identity(manifest_path(archive).lstat())
            expected = digest(original)
            if manifest_digest(archive) != expected or archive_digest(archive) != expected:
                raise ValueError("archive differs from original; no retirement")
            stable(source, original, fingerprint)
        saved = (before.st_blocks * 512 if raw_provider is not None or option_backup is not None
                 else before.st_blocks * 512 - archive.stat().st_blocks * 512 - manifest_path(archive).stat().st_blocks * 512)
        if action == "retire":
            if saved <= 0:
                raise ValueError("archive does not reduce allocated space")
            # Operator is responsible for stopping all writers/readers and
            # certifying archived days are not required online.
            if before_retire is not None:
                before_retire()
                # Recheck the closed source after the final runtime guard.
                stable(source, original, fingerprint)
            if raw_provider is not None:
                # Exact source digest was verified above; recheck both files
                # and the offline gate immediately before retiring.
                check_offline(Path(root) / "run")
                raw_retirement_receipt(root, raw_provider, day, expected)
                stable(source, original, fingerprint)
                if manifest_digest(archive) != expected or archive_digest(archive) != expected:
                    raise ValueError("raw backup changed before retirement")
                check_offline(Path(root) / "run")
                raw_retirement_receipt(root, raw_provider, day, expected)
                stable(source, original, fingerprint)
            if option_backup is not None:
                if (identity(archive.lstat()) != backup_identity
                        or identity(manifest_path(archive).lstat()) != manifest_identity
                        or manifest_digest(archive) != expected):
                    raise ValueError("external option backup changed before retirement")
                stable(source, original, fingerprint)
            source.unlink()
            sync_directory(source.parent)
    return {"action": action, "sha256": expected[0], "source_bytes": expected[1],
            "archive_bytes": archive.stat().st_size, "potential_savings_bytes": saved,
            "source_retired": action == "retire"}


def check_offline(run, expected_state=b"stopped"):
    if expected_state not in (b"stopped", b"running"):
        raise ValueError("invalid expected runtime state")
    with regular_open(run / "desired-state") as desired:
        if desired.read(32).strip() != expected_state:
            raise ValueError("QNext desired state must be stopped" if expected_state == b"stopped"
                             else "QNext desired state changed during activation")
    for name in ("market-core.pid", "data-collector.pid"):
        path = run / name
        if not path.exists() and not path.is_symlink():
            continue
        with regular_open(path) as source:
            raw = source.read(32).strip()
        if not raw.isdigit() or int(raw) <= 1:
            raise ValueError("invalid runtime PID; check service state")
        try:
            os.kill(int(raw), 0)
        except ProcessLookupError:
            continue
        raise ValueError("runtime still active: " + name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("action", choices=("plan", "archive", "verify", "retire", "restore"))
    parser.add_argument("interval", help="research interval (1s/15s), or provider when --raw is selected")
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--raw", action="store_true", help="operate on raw provider-day files using separate backup")
    group.add_argument("--external-options", action="store_true", help="use the configured separate option backup; retirement is worker-only")
    parser.add_argument("utc_day")
    parser.add_argument("--offline-confirmed", action="store_true",
                        help="all writers/readers stopped; archive compatibility checked")
    args = parser.parse_args()
    try:
        root = args.root.resolve(strict=True)
        if args.root.is_symlink() or root == Path("/"):
            raise ValueError("invalid private root")
        if args.external_options and args.action == "retire":
            raise ValueError("external option retirement is restricted to the certified maintenance worker")
        # Archive/restore/verify all use the same host-provisioned destination.
        backup = option_backup_path(root, args.interval, args.utc_day, create=args.action == "archive") if args.external_options else None
        if args.action == "plan":
            report = operation(root, args.interval, args.utc_day, args.action,
                               raw_provider=args.interval if args.raw else None, option_backup=backup)
        else:
            run = safe_directory(root, ("run",))
            fd = os.open(run / "research-archive.lock",
                         os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640)
            with os.fdopen(fd, "r+") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                if args.action in ("retire", "restore"):
                    if not args.offline_confirmed:
                        raise ValueError("offline maintenance confirmation required")
                    check_offline(run)
                report = operation(root, args.interval, args.utc_day, args.action,
                                   args.offline_confirmed, raw_provider=args.interval if args.raw else None, option_backup=backup)
        print(json.dumps(report, indent=2))
    except (OSError, ValueError, EOFError) as exc:
        print(str(exc), file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
