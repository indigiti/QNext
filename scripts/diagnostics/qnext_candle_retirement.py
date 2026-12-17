#!/usr/bin/env python3
"""Automatically audit closed derived days; retire only parity-certified, backed-up data.

Local history references retain transparent access to the original records.
The supervisor owns the lifecycle lock and must already be stopped.
"""
from contextlib import contextmanager, nullcontext
import datetime as dt
import fcntl
import gzip
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import runpy
import stat
import subprocess
import sys
import tempfile
import time

TARGETS = ("10s", "15s", "30s", "45s", "2m", "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h")
MAX_BYTES = 32 * 1024 * 1024
MAX_ENTRIES = 20000
CONFIRM = "CANDLE RETIREMENT READERS BACKUP AND ROLLBACK VERIFIED"
ONE_SECOND_CONFIRM = "1S COLD ARCHIVE AND RESTORE VERIFIED"
EXPIRY_CONFIRM = "30 DAY INTRADAY EXPIRY AND ALL WRITERS VERIFIED"
EXPIRY_FRAMES = ("1s", "5s", "10s", "15s", "30s", "45s", "1m", "2m",
                 "3m", "5m", "10m", "15m", "30m", "45m", "1h", "2h", "3h", "4h")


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


def permanent_market_history(root):
    # Match the Go startup policy: presence, including a dangling symlink
    # or invalid marker, holds destructive candle cleanup.
    config = root / "config"
    try:
        if not stat.S_ISDIR(config.lstat().st_mode):
            return True
        (config / "canonical-candles-permanent").lstat()
        return True
    except FileNotFoundError:
        return False
    except OSError:
        return True

def activate_permanent_history(root, h, offline_confirmed, supervisor_owned=False):
    """Publish the non-destructive retention hold before either writer restarts."""
    if not offline_confirmed and not supervisor_owned:
        raise ValueError("offline confirmation required; stop all writers and supervisors")
    run = h["safe_directory"](root, ("run",))
    config = h["safe_directory"](root, ("config",))
    marker = config / "canonical-candles-permanent"
    value = b"PERMANENT CANONICAL HISTORY/1\n"
    expected = b"stopped"
    if supervisor_owned:
        lifecycle = h["safe_directory"](run, ("supervisor.lock",))
        owner = read_small(lifecycle / "pid", h, 32).strip()
        if owner != str(os.getppid()).encode():
            raise ValueError("permanent recording requires the lifecycle lock owner")
        expected = read_small(run / "desired-state", h, 32).strip()

    def verify_stopped():
        if supervisor_owned and read_small(lifecycle / "pid", h, 32).strip() != owner:
            raise ValueError("supervisor lifecycle ownership changed")
        h["check_offline"](run, expected)

    verify_stopped()
    with os.fdopen(os.open(run / "storage-days.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK, 0o640), "r+") as lock:
        info = os.fstat(lock.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise ValueError("unsafe storage maintenance lock")
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        verify_stopped()
        if os.path.lexists(marker):
            if marker.is_symlink() or not marker.is_file():
                raise ValueError("unsafe permanent-history marker; retention remains held")
            h["sync_directory"](config)
            return {"state": "ALREADY_PROTECTED", "restart_required": True, "write_omission": False}
        fd, name = tempfile.mkstemp(prefix=".canonical-permanent-", dir=config)
        temp = Path(name)
        try:
            with os.fdopen(fd, "wb") as output:
                output.write(value)
                output.flush()
                os.fchmod(output.fileno(), 0o640)
                os.fsync(output.fileno())
            verify_stopped()
            h["publish_no_replace"](temp, marker)
        finally:
            temp.unlink(missing_ok=True)
        return {"state": "PROTECTED", "restart_required": True, "write_omission": False}



def one_second_days(root, h):
    if permanent_market_history(root):
        return None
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
    result = set()
    for entry in data["kept"]:
        if (not isinstance(entry, dict) or not isinstance(entry.get("symbol"), str)
                or not re.fullmatch(r"[A-Za-z0-9_.+-]{1,80}", entry["symbol"])
                or entry["symbol"] in (".", "..") or not isinstance(entry.get("date"), str)):
            raise ValueError("invalid kept-day entry")
        date = dt.date.fromisoformat(entry["date"])
        if date.isoformat() != entry["date"]:
            raise ValueError("invalid kept-day date")
        result.add((entry["symbol"], entry["date"]))
    return result


def base_jsonl(source):
    return source.with_suffix("") if source.suffix == ".gz" else source


def single_base(source):
    base = base_jsonl(source)
    sibling = base if source != base else Path(str(base) + ".gz")
    return not os.path.lexists(sibling) and not os.path.lexists(str(base) + ".ref")


def bounded_digest(handle, output=None, limit=MAX_BYTES):
    digest = hashlib.sha256()
    size = 0
    while chunk := handle.read(min(1024 * 1024, limit - size + 1)):
        size += len(chunk)
        if size > limit:
            raise ValueError("decoded candle partition exceeds bound")
        digest.update(chunk)
        if output is not None:
            output.write(chunk)
    return digest.hexdigest(), size


def gzip_digest(handle, limit=MAX_BYTES):
    with gzip.GzipFile(fileobj=handle) as decoded:
        return bounded_digest(decoded, limit=limit)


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
                        if not re.fullmatch(r"\d{4}-\d{2}-\d{2}\.jsonl(?:\.gz)?", source.name):
                            continue
                        try:
                            date = dt.date.fromisoformat(base_jsonl(source).name[:-6])
                            if date.strftime("%Y/%m") != year.name + "/" + month.name or (symbol.name, date.isoformat()) in pins:
                                continue
                            if target == "1s" and date >= now.date() - dt.timedelta(days=seconds - 1):
                                continue
                            info = h["eligible"](source, date, now)
                        except (OSError, ValueError):
                            continue
                        if info.st_dev != device or not 0 < info.st_size <= MAX_BYTES or info.st_blocks * 512 <= 4096:
                            continue
                        if not single_base(source):
                            continue
                        rows.append((str(source.relative_to(root)), source, date))
    return sorted(rows)


def certify(root, binary, source, date, h):
    if not single_base(source):
        raise ValueError("history overlay or reference requires separate review")
    with h["regular_open"](source) as handle:
        before = h["identity"](os.fstat(handle.fileno()))
        if source.suffix == ".gz":
            # Bound decompression before the external Go audit opens the file.
            gzip_digest(handle)
            handle.seek(0)
            with gzip.GzipFile(fileobj=handle) as decoded:
                line = decoded.readline(1024 * 1024)
        else:
            line = handle.readline(1024 * 1024)
        record = json.loads(line)
        h["stable"](source, handle, before)
    if not isinstance(record, dict):
        raise ValueError("invalid history record")
    relative = base_jsonl(source).relative_to(root / "storage/market")
    symbol, target = relative.parts[:2]
    instrument = record.get("instrument_id")
    if not isinstance(instrument, str) or len(instrument) > 128 or instrument.replace(":", "_").replace("/", "_").replace("\\", "_") != symbol or record.get("timeframe") != target:
        raise ValueError("history identity mismatch")
    source_tfs = ("5s", "1m") if target == "1s" else ("5s" if target.endswith("s") else "1m",)
    for source_tf in source_tfs:
        canonical = root / "storage/market" / symbol / source_tf / relative.parts[2] / relative.parts[3] / base_jsonl(source).name
        total = 0
        for part in (canonical, Path(str(canonical) + ".gz")):
            if not os.path.lexists(part):
                continue
            info = part.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_dev != root.stat().st_dev or part.resolve(strict=True) != part:
                raise ValueError("unsafe canonical source")
            if part.suffix == ".gz":
                with h["regular_open"](part) as handle:
                    total += gzip_digest(handle, max(0, MAX_BYTES - total))[1]
                    h["stable"](part, handle, h["identity"](info))
            else:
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
    relative = base_jsonl(source).relative_to(root / "storage/market")
    parent = h["safe_directory"](base, ("market", *relative.parts[:-1]), create=True)
    if parent.stat().st_dev != base.stat().st_dev:
        raise ValueError("unexpected backup mount boundary")
    return parent / (relative.name + ".gz")


def retire(root, source, before, audit, h):
    if permanent_market_history(root) and source.relative_to(root / "storage/market").parts[1] in ("1s", "5s", "1m"):
        raise ValueError("permanent canonical candle history is protected")
    bars_sha = audit.get("bars_sha256")
    canonical_exact = audit.get("canonical_exact")
    if not isinstance(bars_sha, str) or not re.fullmatch(r"[a-f0-9]{64}", bars_sha) or type(canonical_exact) is not bool:
        raise ValueError("certification is missing exact Bar digest evidence")
    backup = backup_path(root, source, h)
    reference = Path(str(base_jsonl(source)) + ".ref")
    if not single_base(source):
        raise ValueError("history overlay or reference requires separate review")
    with h["regular_open"](source) as original:
        fingerprint = h["identity"](os.fstat(original.fileno()))
        if fingerprint != before:
            raise ValueError("history changed after certification")
        compressed = source.suffix == ".gz"
        expected = gzip_digest(original) if compressed else bounded_digest(original)
        original.seek(0)
        if not os.path.lexists(backup):
            fs = os.statvfs(backup.parent)
            if fs.f_bavail * fs.f_frsize < source.stat().st_size + 1024**3:
                raise ValueError("insufficient backup reserve")
            fd, name = tempfile.mkstemp(prefix=".candle-backup-", dir=backup.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "wb") as output:
                    if compressed:
                        bounded_digest(original, output)
                    else:
                        with gzip.GzipFile(filename="", mode="wb", fileobj=output, compresslevel=6, mtime=0) as packed:
                            if bounded_digest(original, packed) != expected:
                                raise ValueError("history changed during backup")
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                with h["regular_open"](temp) as packed:
                    if gzip_digest(packed) != expected:
                        raise ValueError("backup roundtrip mismatch")
                h["stable"](source, original, fingerprint)
                h["publish_no_replace"](temp, backup)
            finally:
                temp.unlink(missing_ok=True)
        with h["regular_open"](backup) as packed:
            backup_identity = h["identity"](os.fstat(packed.fileno()))
            if gzip_digest(packed) != expected:
                raise ValueError("existing backup differs from certified source")
            packed.seek(0)
            sha, size = bounded_digest(packed)
            h["stable"](backup, packed, backup_identity)
            if not 0 < size <= MAX_BYTES:
                raise ValueError("backup exceeds reference size limit")
            fd, name = tempfile.mkstemp(prefix=".candle-ref-", dir=source.parent)
            temp = Path(name)
            try:
                with os.fdopen(fd, "w") as output:
                    receipt = {"schema": "QNEXT.HISTORY.RETIRED/1", "sha256": sha, "bytes": size,
                               "bars_sha256": bars_sha, "canonical_exact": canonical_exact}
                    proof = audit.get("dependencies")
                    if isinstance(proof, dict) and proof.get("schema") == "QNEXT.CANONICAL.DEPENDENCY/1":
                        candidate = dict(receipt, dependencies=proof)
                        # Never trade away the existing local space saving.
                        # Keep older readers/restore tools compatible with the
                        # base receipt even when the evidence is omitted.
                        encoded = json.dumps(candidate, separators=(",", ":"))
                        if len(encoded.encode("utf-8")) <= min(4096, source.stat().st_blocks * 512 // 4):
                            receipt = candidate
                    json.dump(receipt, output, separators=(",", ":"))
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                savings = source.stat().st_blocks * 512 - temp.stat().st_blocks * 512
                if savings <= 0:
                    return {"state": "NO_LOCAL_SAVINGS"}
                h["check_offline"](root / "run")
                h["stable"](source, original, fingerprint)
                h["stable"](backup, packed, backup_identity)
                if not single_base(source):
                    raise ValueError("history overlay or reference appeared")
                h["publish_no_replace"](temp, reference)
                h["stable"](source, original, fingerprint)
                source.unlink()
                h["sync_directory"](source.parent)
            finally:
                temp.unlink(missing_ok=True)
    return {"state": "RETIRED_WITH_VERIFIED_BACKUP", "reclaimed_bytes": savings,
            "archive_bytes": size, "sha256": sha}


def expiry_enabled(root, h):
    if permanent_market_history(root):
        return False
    marker = root / "config/candle-expiry-30d-enabled"
    if marker.parent.is_symlink() or marker.is_symlink():
        raise ValueError("unsafe expiry marker")
    return marker.exists() and read_small(marker, h, 128).decode().strip() == EXPIRY_CONFIRM


# Conservative UTC upper bounds for calendar buckets. Do not delete a
# calendar bar if any part of its possible coverage overlaps retained days.
CALENDAR_SPAN = {"1D": 2, "1W": 8, "1M": 32, "3M": 93, "6M": 185, "12M": 367}

def expiry_sweep(root, now, h, selected=None, bulk_cutoff=None, include_calendar=False, guard=None):
    """Called under lifecycle/storage locks and online closed-history lock when applicable."""
    if permanent_market_history(root):
        return {"state": "EXPIRY_HELD", "reclaimed_bytes": 0, "deleted_files": 0,
                "reason": "Permanent market history: blanket candle expiry is disabled; use certified retirement."}
    if selected is None and bulk_cutoff is None and not expiry_enabled(root, h):
        return {"state": "EXPIRY_DISABLED", "reclaimed_bytes": 0}
    guard = guard or (lambda: h["check_offline"](root / "run"))
    guard()
    cutoff = bulk_cutoff or (now.date() - dt.timedelta(days=10 if selected else 29))
    market = root / "storage/market"
    device = root.stat().st_dev
    pins = kept_days(root, h)
    rows = {}
    held = set()
    entries = 0

    def children(parent):
        nonlocal entries
        for path in parent.iterdir():
            entries += 1
            if entries > MAX_ENTRIES:
                raise ValueError("expiry scan exceeds entry budget; no deletion started")
            yield path

    def dirs(parent, pattern):
        for path in children(parent):
            if re.fullmatch(pattern, path.name) and path.name not in (".", ".."):
                info = path.lstat()
                if stat.S_ISDIR(info.st_mode) and info.st_dev == device:
                    yield path
                elif stat.S_ISLNK(info.st_mode) or info.st_dev != device:
                    raise ValueError("unsafe expiry directory")

    if market.is_symlink() or market.parent.is_symlink():
        raise ValueError("unsafe market root")
    if not market.is_dir():
        return {"state": "NO_EXPIRED_DATA", "cutoff_utc": cutoff.isoformat(), "reclaimed_bytes": 0}
    if market.stat().st_dev != device:
        raise ValueError("unexpected market mount")
    for symbol in dirs(market, r"[A-Za-z0-9_.+-]{1,80}"):
        if selected and symbol.name != selected[0]:
            continue
        for lane in dirs(symbol, r"(?:1s|5s|10s|15s|30s|45s|1m|2m|3m|5m|10m|15m|30m|45m|1h|2h|3h|4h|1D|1W|1M|3M|6M|12M)"):
            calendar_span = CALENDAR_SPAN.get(lane.name, 0)
            if lane.name not in EXPIRY_FRAMES and not (include_calendar and calendar_span):
                continue
            for year in dirs(lane, r"\d{4}"):
                if selected and year.name != selected[1][:4]:
                    continue
                for month in dirs(year, r"\d{2}"):
                    if selected and month.name != selected[1][5:7]:
                        continue
                    for source in children(month):
                        match = re.fullmatch(r"(\d{4}-\d{2}-\d{2})\.jsonl(?:\.gz|\.ref)?", source.name)
                        if not match:
                            continue
                        try:
                            day = dt.date.fromisoformat(match[1])
                        except ValueError:
                            continue
                        if not 2000 <= day.year <= 2100 or day.strftime("%Y/%m") != year.name + "/" + month.name or day >= cutoff:
                            continue
                        key = (symbol.name, day.isoformat())
                        if selected and key != selected:
                            continue
                        if key in pins:
                            continue
                        if calendar_span:
                            end = day + dt.timedelta(days=calendar_span)
                            if end > cutoff or any(sym == symbol.name and day.isoformat() <= pin < end.isoformat()
                                                   for sym, pin in pins):
                                continue
                        try:
                            info = h["eligible"](source, day, now)
                            if info.st_dev != device or source.resolve(strict=True) != source:
                                raise ValueError("unsafe expired partition")
                        except (OSError, ValueError):
                            held.add(key)
                            continue
                        rows.setdefault(key, []).append((source, h["identity"](info), info.st_blocks * 512))
    eligible = sorted(key for key in rows if key not in held)
    fs = os.statvfs(root)
    report = {"state": "NO_EXPIRED_DATA", "cutoff_utc": cutoff.isoformat(),
              "eligible_days": len(eligible), "held_days": len(held), "kept_days": len(pins),
              "deleted_files": 0, "deleted_days": 0, "reclaimed_bytes": 0,
              "before_free_bytes": fs.f_bavail * fs.f_frsize}
    # Bounded batches. All members of a symbol/day must be eligible before
    # any are removed. Interrupted passes resume on the next sweep.
    try:
        for key in eligible[:32]:
            guard()
            if (selected is None and bulk_cutoff is None and not expiry_enabled(root, h)) or key in kept_days(root, h):
                break
            members = rows[key]
            if any(source.resolve(strict=True) != source or h["identity"](source.lstat()) != fingerprint
                   for source, fingerprint, _ in members):
                report["held_days"] += 1
                continue
            for source, fingerprint, blocks in members:
                if permanent_market_history(root):
                    raise ValueError("permanent history policy changed during expiry")
                if h["identity"](source.lstat()) != fingerprint:
                    raise ValueError("partition changed during expiry")
                source.unlink()
                report["deleted_files"] += 1
                report["reclaimed_bytes"] += blocks
                h["sync_directory"](source.parent)
            report["deleted_days"] += 1
        if report["deleted_files"]:
            report["state"] = "EXPIRED"
        elif eligible or held:
            report["state"] = "EXPIRY_HELD"
    except (OSError, ValueError) as exc:
        report.update(state="EXPIRY_FAILED", error=str(exc)[:500])
    fs = os.statvfs(root)
    report["after_free_bytes"] = fs.f_bavail * fs.f_frsize
    return report


def write_manual_report(path, report):
    fd, name = tempfile.mkstemp(prefix=".manual-remove-", dir=path.parent)
    try:
        with os.fdopen(fd, "w") as output:
            json.dump(report, output)
            output.flush()
            os.fchmod(output.fileno(), 0o640)
            os.fsync(output.fileno())
        os.replace(name, path)
    finally:
        Path(name).unlink(missing_ok=True)


def online_optional_guard(root, scope, h):
    """Prove the managed running producers have optional persistence OFF.

    Supervisor holds its lifecycle lock, including across this call. Never
    infer the active configuration from saved settings or print process env.
    """
    if scope not in ("raw", "options"):
        raise ValueError("online cleanup is limited to optional datasets")
    if read_small(root / "run/desired-state", h, 32).strip() != b"running":
        raise ValueError("runtime is transitioning; retry on next pass")
    for name, required in (("market-core", True), ("data-collector", False)):
        pidfile = root / "run" / (name + ".pid")
        if not os.path.lexists(pidfile):
            if required:
                raise ValueError("Market Core PID unavailable")
            continue
        pid = read_small(pidfile, h, 32).strip()
        if not pid.isdigit() or int(pid) <= 1:
            raise ValueError("invalid runtime PID")
        proc = Path("/proc") / pid.decode()
        try:
            exe = Path(os.readlink(proc / "exe"))
            if not re.fullmatch(r"qnext-" + name + r"(?:-[A-Za-z0-9._-]+)?", exe.name):
                raise ValueError("runtime PID identity mismatch")
            with (proc / "environ").open("rb") as handle:
                raw = handle.read(1024 * 1024 + 1)
            if len(raw) > 1024 * 1024:
                raise ValueError("runtime environment exceeds bound")
            keys = (b"QNEXT_STORAGE_ROOT", b"QNEXT_SHARED_UPSTOX",
                    b"QNEXT_RESEARCH_OPTION_SNAPSHOT_INTERVALS",
                    b"QNEXT_RAW_CAPTURE", b"QNEXT_DATA_COLLECTOR_RAW_CAPTURE")
            values = {}
            for item in raw.split(b"\0"):
                key, sep, value = item.partition(b"=")
                if sep and key in keys:
                    if key in values:
                        raise ValueError("ambiguous runtime setting")
                    values[key] = value
            if os.fsdecode(values.get(b"QNEXT_STORAGE_ROOT", b"")) != str(root / "storage"):
                raise ValueError("runtime storage root mismatch")
            if name == "data-collector" and values.get(b"QNEXT_SHARED_UPSTOX") == b"1":
                continue  # shared collector returns before constructing capture writers
            if scope == "options":
                disabled = values.get(b"QNEXT_RESEARCH_OPTION_SNAPSHOT_INTERVALS") == b"off"
            else:
                key = b"QNEXT_RAW_CAPTURE" if name == "market-core" else b"QNEXT_DATA_COLLECTOR_RAW_CAPTURE"
                disabled = values.get(key) == b"0"
            if not disabled:
                raise ValueError("active " + name + " " + scope + " recording is not OFF")
        except OSError as exc:
            raise ValueError("cannot verify active " + name + " recording") from exc
    conn = http.client.HTTPConnection("127.0.0.1", 18080, timeout=2)
    try:
        conn.request("GET", "/api/v1/feed-status", headers={"Accept": "application/json"})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError("live recording telemetry unavailable")
        raw = response.read(4 * 1024 * 1024 + 1)
        if len(raw) > 4 * 1024 * 1024:
            raise ValueError("live recording telemetry exceeds bound")
        feed = json.loads(raw)
        if not isinstance(feed, dict) or (scope == "options" and feed.get("option_recording") != "off") or (
                scope == "raw" and feed.get("raw_capture_configured") is not False):
            raise ValueError("live telemetry does not confirm recording OFF")
    except (OSError, http.client.HTTPException) as exc:
        raise ValueError("live recording telemetry unavailable") from exc
    finally:
        conn.close()


def online_history_guard(root, h):
    """Only managed runtimes launched with the new writer protocol qualify."""
    if read_small(root / "run/desired-state", h, 32).strip() != b"running":
        raise ValueError("runtime transitioning")
    pids = []
    for name, required in (("market-core", True), ("data-collector", False)):
        pidfile = root / "run" / (name + ".pid")
        if not os.path.lexists(pidfile):
            if required:
                raise ValueError("Market Core PID unavailable")
            continue
        pid = read_small(pidfile, h, 32).strip()
        if not pid.isdigit() or int(pid) <= 1:
            raise ValueError("invalid runtime PID")
        proc = Path("/proc") / pid.decode()
        try:
            exe = Path(os.readlink(proc / "exe"))
            if not re.fullmatch(r"qnext-" + name + r"(?:-[A-Za-z0-9._-]+)?", exe.name):
                raise ValueError("runtime executable identity mismatch")
            with (proc / "environ").open("rb") as handle:
                raw = handle.read(1024 * 1024 + 1)
            if len(raw) > 1024 * 1024:
                raise ValueError("runtime environment exceeds bound")
            values = raw.split(b"\0")
            if (values.count(b"QNEXT_ONLINE_RETENTION_V1=1") != 1
                    or values.count(b"QNEXT_STORAGE_ROOT=" + os.fsencode(root / "storage")) != 1
                    or sum(v.startswith(b"QNEXT_ONLINE_RETENTION_V1=") for v in values) != 1
                    or sum(v.startswith(b"QNEXT_STORAGE_ROOT=") for v in values) != 1):
                raise ValueError("active runtime does not implement retention protocol V1")
        except OSError as exc:
            raise ValueError("cannot verify active retention writer") from exc
        pids.append(proc)
    return pids


@contextmanager
def history_cleanup_lock(root):
    storage = root / "storage"
    info = storage.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_dev != root.stat().st_dev:
        raise ValueError("unsafe retention storage root")
    with os.fdopen(os.open(storage / ".history-retention.lock",
                          os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as lock:
        info = os.fstat(lock.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise ValueError("unsafe retention lock")
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


def ensure_journal_closed(root, rows, h):
    # A long-idle process can still retain a daily journal descriptor.
    # Do not unlink it until that descriptor is closed.
    identities = {(p.stat().st_dev, p.stat().st_ino) for p, _, _ in rows}
    for proc in online_history_guard(root, h):
        for i, fd in enumerate((proc / "fd").iterdir()):
            if i >= 4096:
                raise ValueError("runtime descriptor scan exceeds bound")
            try:
                info = fd.stat()
            except FileNotFoundError:
                continue
            if (info.st_dev, info.st_ino) in identities:
                raise ValueError("expired journal still open by runtime")


def remove_optional_day(root, scope, day, now, h, guard=None, online_journal=False):
    """Explicitly discard one day's optional raw or option-snapshot files."""
    if scope not in ("raw", "options", "journal"):
        raise ValueError("unknown dataset")
    if scope == "journal" and guard is not None and not online_journal:
        raise ValueError("journal cleanup requires retention lock")
    guard = guard or (lambda: h["check_offline"](root / "run"))
    guard()
    if any(date == day for _, date in kept_days(root, h)):
        raise ValueError("a symbol on this date is marked Keep")
    parts = ("storage", "raw") if scope == "raw" else ("storage", "research", "synthetic" if scope == "journal" else "options")
    base = root
    device = root.stat().st_dev
    for part in parts:
        base = base / part
        if not os.path.lexists(base):
            return {"state": "NO_EXPIRED_DATA", "reclaimed_bytes": 0}
        info = base.lstat()
        if not stat.S_ISDIR(info.st_mode) or info.st_dev != device:
            raise ValueError("unsafe dataset directory")
    rows = []
    with os.fdopen(os.open(root / "run/research-archive.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        for index, lane in enumerate(base.iterdir()):
            if index >= 250:
                raise ValueError("dataset lane limit exceeded")
            if scope == "raw":
                if not re.fullmatch(r"[a-z0-9_-]{1,80}", lane.name):
                    continue
            elif lane.name not in (("1s",) if scope == "journal" else ("1s", "15s")):
                continue
            parent = lane
            for part in ("", day[:4], day[5:7]):
                if part:
                    parent = parent / part
                if not os.path.lexists(parent):
                    break
                info = parent.lstat()
                if not stat.S_ISDIR(info.st_mode) or info.st_dev != device:
                    raise ValueError("unsafe dataset partition")
            else:
                for suffix in (".jsonl", ".jsonl.gz"):
                    path = parent / (day + suffix)
                    if not os.path.lexists(path):
                        continue
                    info = h["eligible"](path, dt.date.fromisoformat(day), now)
                    if info.st_dev != device or path.resolve(strict=True) != path:
                        raise ValueError("unsafe dataset file")
                    rows.append((path, h["identity"](info), info.st_blocks * 512))
        if online_journal:
            ensure_journal_closed(root, rows, h)
        fs = os.statvfs(root)
        report = {"state": "NO_EXPIRED_DATA", "deleted_files": 0, "reclaimed_bytes": 0,
                  "before_free_bytes": fs.f_bavail * fs.f_frsize}
        try:
            guard()
            if any(h["identity"](p.lstat()) != identity or p.resolve(strict=True) != p for p, identity, _ in rows):
                raise ValueError("dataset changed during preflight")
            for path, identity, blocks in rows:
                if h["identity"](path.lstat()) != identity:
                    raise ValueError("dataset changed during removal")
                path.unlink()
                report["deleted_files"] += 1
                report["reclaimed_bytes"] += blocks
                h["sync_directory"](path.parent)
            if rows:
                report["state"] = "EXPIRED"
        except (OSError, ValueError) as exc:
            report.update(state="EXPIRY_FAILED", error=str(exc)[:500])
        fs = os.statvfs(root)
        report["after_free_bytes"] = fs.f_bavail * fs.f_frsize
        return report


def expired_optional_days(root, cutoff, h, include_journal=False):
    """Bounded metadata walk of known active dataset layouts only."""
    device = root.stat().st_dev
    pins = {day for _, day in kept_days(root, h)}
    entries = 0
    result = set()

    def children(parent):
        nonlocal entries
        for child in parent.iterdir():
            entries += 1
            if entries > MAX_ENTRIES:
                raise ValueError("optional recycle scan exceeds entry budget")
            yield child

    def directory(path):
        if not os.path.lexists(path):
            return False
        info = path.lstat()
        if not stat.S_ISDIR(info.st_mode) or info.st_dev != device:
            raise ValueError("unsafe optional dataset directory")
        return True

    datasets = [("raw", ("storage", "raw")), ("options", ("storage", "research", "options"))]
    if include_journal:
        datasets.append(("journal", ("storage", "research", "synthetic")))
    for scope, parts in datasets:
        base = root
        for part in parts:
            base = base / part
            if not directory(base):
                break
        else:
            for lane in children(base):
                if (scope == "raw" and not re.fullmatch(r"[a-z0-9_-]{1,80}", lane.name)
                        or scope == "options" and lane.name not in ("1s", "15s")
                        or scope == "journal" and lane.name != "1s"):
                    continue
                if not directory(lane):
                    continue
                for year in children(lane):
                    if not re.fullmatch(r"20\d{2}", year.name) or int(year.name) > cutoff.year or not directory(year):
                        continue
                    for month in children(year):
                        if not re.fullmatch(r"0[1-9]|1[0-2]", month.name) or not directory(month):
                            continue
                        for path in children(month):
                            match = re.fullmatch(r"(\d{4}-\d{2}-\d{2})\.jsonl(?:\.gz)?", path.name)
                            if not match:
                                continue
                            try:
                                day = dt.date.fromisoformat(match[1])
                            except ValueError:
                                continue
                            if day < cutoff and day.strftime("%Y/%m") == year.name + "/" + month.name and match[1] not in pins:
                                result.add((scope, match[1]))
    return sorted(result)


def recycle_pass(root, request, now, h, online=False):
    """One bounded pass; retain cumulative counters for the same request."""
    cutoff = dt.date.fromisoformat(request["date"])
    stamp = dt.datetime.fromisoformat(request["requested_at"])
    if cutoff != stamp.astimezone(dt.timezone.utc).date() - dt.timedelta(days=29):
        raise ValueError("invalid recycle cutoff")
    if not 0 <= (now - stamp).total_seconds() <= 86400:
        raise ValueError("recycle request expired; submit again")
    if not online:
        h["check_offline"](root / "run")
    report = {"state": "RUNNING", "error": "", "reclaimed_bytes": int(request.get("reclaimed_bytes", 0)),
              "deleted_files": int(request.get("deleted_files", 0))}
    fs = os.statvfs(root)
    report["before_free_bytes"] = request.get("before_free_bytes", fs.f_bavail * fs.f_frsize)
    def accumulate(result):
        report["reclaimed_bytes"] += result.get("reclaimed_bytes", 0)
        report["deleted_files"] += result.get("deleted_files", 0)

    # Process optional snapshots first: they normally dominate storage.
    # A held date is skipped for this request; never starve other dates.
    held = set(request.get("held_optional", []))
    try:
        full_scope = request.get("include_expired_recovery") is True
        history_online = False
        history_blocked = ""
        if online and full_scope:
            try:
                online_history_guard(root, h)
                history_online = True
            except (OSError, ValueError) as exc:
                history_blocked = str(exc)[:180]
        optional = [row for row in expired_optional_days(root, cutoff, h, include_journal=full_scope and (not online or history_online))
                    if ":".join(row) not in held]
        blocked = {}
        if online:
            for scope in sorted({scope for scope, _ in optional}):
                try:
                    if scope != "journal":
                        online_optional_guard(root, scope, h)
                except (OSError, ValueError) as exc:
                    blocked[scope] = str(exc)[:180]
        available = [row for row in optional if row[0] not in blocked]
        limit = 4 if online else 12
        for scope, day in available[:limit]:
            try:
                journal_online = online and scope == "journal"
                guard = ((lambda: online_history_guard(root, h)) if journal_online
                         else (lambda scope=scope: online_optional_guard(root, scope, h)) if online else None)
                with history_cleanup_lock(root) if journal_online else nullcontext():
                    result = remove_optional_day(root, scope, day, now, h, guard=guard, online_journal=journal_online)
                accumulate(result)
                if result["state"] == "EXPIRY_FAILED":
                    report.update(state="FAILED", error=result.get("error", "optional deletion failed"))
                    break
            except BlockingIOError:
                report.update(state="QUEUED", error="Historical partition busy; retrying next pass.")
                break
            except (OSError, ValueError) as exc:
                if online:
                    try:
                        if scope == "journal":
                            online_history_guard(root, h)
                        else:
                            online_optional_guard(root, scope, h)
                    except (OSError, ValueError) as guard_error:
                        blocked[scope] = str(guard_error)[:180]
                        break
                held.add(scope + ":" + day)
                report["error"] = str(exc)[:300]
                if len(held) >= 100:
                    report.update(state="FAILED", error="Too many held optional dates; inspect storage.")
                    break
        if report["state"] not in ("FAILED", "QUEUED"):
            if len(available) > limit:
                report["state"] = "QUEUED"
            elif online and not history_online:
                report["state"] = "WAITING_FOR_WRITERS" if blocked or history_blocked else "WAITING_FOR_STOP"
                report["error"] = ("; ".join(blocked.values()) or history_blocked or
                                   "Legacy request excludes online candle cleanup; submit expanded Recycle.")
            else:
                try:
                    with history_cleanup_lock(root) if online else nullcontext():
                        guard = (lambda: online_history_guard(root, h)) if online else None
                        result = expiry_sweep(root, now, h, bulk_cutoff=cutoff, include_calendar=full_scope, guard=guard)
                except BlockingIOError:
                    result = {"state": "BUSY"}
                accumulate(result)
                report["held_candle_days"] = result.get("held_days", 0)
                if result["state"] == "BUSY":
                    report.update(state="QUEUED", error="Historical readers busy; retrying next pass.")
                elif result["state"] == "EXPIRY_FAILED":
                    report.update(state="FAILED", error=result.get("error", "candle deletion failed"))
                elif result.get("eligible_days", 0) > result.get("deleted_days", 0) and result.get("deleted_days", 0) > 0:
                    report["state"] = "QUEUED"
                elif blocked:
                    report.update(state="WAITING_FOR_WRITERS", error="; ".join(blocked.values()))
                elif held or result.get("held_days", 0) or result["state"] == "EXPIRY_HELD":
                    report["state"] = "COMPLETED_WITH_HELD"
                else:
                    report["state"] = "COMPLETED"
    except (OSError, ValueError) as exc:
        report.update(state="FAILED", error=str(exc)[:500])
    report["held_optional"] = sorted(held)
    if report["deleted_files"] > int(request.get("deleted_files", 0)):
        report["last_removal_at"] = now.isoformat()
    fs = os.statvfs(root)
    report["after_free_bytes"] = fs.f_bavail * fs.f_frsize
    return report


def daily_recycle_enabled(root):
    path = root / "config/storage-policy.json"
    if not os.path.lexists(path):
        return False
    helper = Path(__file__).with_name("qnext-storage-maintenance")
    if not helper.exists():
        helper = Path(__file__).with_name("qnext_storage_maintenance.py")
    return runpy.run_path(str(helper))["policy"](root)["online_recycle_daily"]


def schedule_daily_recycle(root, path, request, now, h):
    """Called under storage-days lock; one explicitly authorized run per UTC day."""
    if not daily_recycle_enabled(root):
        if request and request.get("automatic_daily") is True and request.get("state") in (
                "QUEUED", "WAITING_FOR_WRITERS", "WAITING_FOR_STOP"):
            request = {**request, "state": "CANCELLED", "error": "Daily retention disabled.",
                       "checked_at": now.isoformat()}
            write_manual_report(path, request)
        return request
    if request and request.get("state") in ("QUEUED", "RUNNING", "WAITING_FOR_WRITERS", "WAITING_FOR_STOP"):
        return request
    today = now.date().isoformat()
    marker = root / "run/storage-recycle-daily.json"
    if os.path.lexists(marker):
        prior = json.loads(read_small(marker, h, 512))
        if not isinstance(prior, dict) or prior.get("schema") != "QNEXT.STORAGE.DAILY_RECYCLE/1":
            raise ValueError("invalid daily recycle scheduler status")
        if prior.get("date") == today:
            return request
    cutoff = (now.date() - dt.timedelta(days=29)).isoformat()
    # A manually completed expanded recycle today satisfies today's policy.
    if not (request and request.get("scope") == "recycle" and request.get("date") == cutoff
            and request.get("include_expired_recovery") is True
            and request.get("state") in ("COMPLETED", "COMPLETED_WITH_HELD")):
        request = {"schema": "QNEXT.STORAGE.MANUAL_REMOVE/1", "scope": "recycle",
                   "state": "QUEUED", "symbol": "all", "date": cutoff,
                   "requested_at": now.isoformat(), "include_expired_recovery": True,
                   "automatic_daily": True, "deleted_files": 0, "reclaimed_bytes": 0}
        write_manual_report(path, request)
    write_manual_report(marker, {"schema": "QNEXT.STORAGE.DAILY_RECYCLE/1", "date": today})
    return request


def manual_remove_pass(root, now, h, online=False, schedule_daily=False):
    # Supervisor already holds lifecycle lock. Reuse storage-days lock and
    # the same bounded expiry engine, restricted to exactly one selected day.
    path = root / "run/storage-manual-remove.json"
    if not os.path.lexists(path) and not schedule_daily:
        return False
    with os.fdopen(os.open(root / "run/storage-days.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        request = json.loads(read_small(path, h, 8192)) if os.path.lexists(path) else None
        if request is not None and (not isinstance(request, dict) or request.get("schema") != "QNEXT.STORAGE.MANUAL_REMOVE/1"):
            raise ValueError("invalid manual removal request")
        if schedule_daily:
            try:
                request = schedule_daily_recycle(root, path, request, now, h)
            except (OSError, ValueError, KeyError, TypeError):
                # Invalid automatic policy must not suppress an independently
                # confirmed manual request; never authorize new automatic work.
                if request is None or request.get("automatic_daily") is True:
                    raise
        if request is None:
            return False
        if request.get("state") == "RUNNING":
            # Acquiring the same exclusive request lock proves no previous
            # worker owns this request. Never leave a timed-out pass stuck.
            write_manual_report(path, {**request, "state": "FAILED",
                "error": "Previous pass interrupted; counts may be partial. Refresh and submit again.",
                "checked_at": now.isoformat()})
            return True
        pending = ("QUEUED", "WAITING_FOR_WRITERS", "WAITING_FOR_STOP")
        # Reconfirmation is necessary only to expand the legacy scope online.
        # A stopped runtime may still honor the original limited consent.
        legacy_offline = (not online and request.get("state") == "RECONFIRM_REQUIRED"
                          and request.get("scope") == "recycle"
                          and request.get("include_expired_recovery") is not True)
        if request.get("state") not in pending and not legacy_offline:
            return False
        symbol, day = request.get("symbol"), request.get("date")
        scope = request.get("scope", "candles")
        # Legacy consent is not silently expanded. Report the actionable state
        # rather than keeping the old stopped-maintenance status indefinitely.
        if online and scope == "recycle" and request.get("include_expired_recovery") is not True and request.get("state") == "WAITING_FOR_STOP":
            write_manual_report(path, {**request, "state": "RECONFIRM_REQUIRED",
                "error": "Confirm Recycle again to include online expired candle and journal cleanup.",
                "checked_at": now.isoformat()})
            return True
        if scope == "recycle":
            try:
                if not online:
                    h["check_offline"](root / "run")
                write_manual_report(path, {**request, "state": "RUNNING"})
                result = recycle_pass(root, request, now, h, online=online)
            except (OSError, ValueError, TypeError, KeyError) as exc:
                result = {"state": "FAILED", "error": str(exc)[:500]}
            write_manual_report(path, {**request, **result, "checked_at": now.isoformat()})
            return True
        try:
            if not isinstance(symbol, str) or not re.fullmatch(r"[A-Za-z0-9_.+-]{1,80}", symbol) or symbol in (".", ".."):
                raise ValueError("invalid symbol")
            date = dt.date.fromisoformat(day)
            if date.isoformat() != day or not 2000 <= date.year <= 2100 or date >= now.date() - dt.timedelta(days=10):
                raise ValueError("manual removal requires a day older than 10 UTC days")
            stamp = dt.datetime.fromisoformat(request["requested_at"])
            if not 0 <= (now - stamp).total_seconds() <= 1800:
                raise ValueError("manual request expired; submit again")
            if scope not in ("candles", "raw", "options"):
                raise ValueError("unknown removal scope")
            if (symbol, day) in kept_days(root, h):
                raise ValueError("day is marked Keep")
            guard = None
            if online:
                if scope == "candles" and date >= now.date() - dt.timedelta(days=29):
                    write_manual_report(path, {**request, "state": "WAITING_FOR_STOP",
                        "error": "Retained candle date requires stopped maintenance.",
                        "checked_at": now.isoformat()})
                    return True
                guard = ((lambda: online_history_guard(root, h)) if scope == "candles"
                         else (lambda: online_optional_guard(root, scope, h)))
                try:
                    guard()
                except (OSError, ValueError) as exc:
                    write_manual_report(path, {**request, "state": "WAITING_FOR_WRITERS",
                        "error": str(exc)[:500], "checked_at": now.isoformat()})
                    return True
            else:
                h["check_offline"](root / "run")
            # The same lock coordinates every online candle removal.
            with history_cleanup_lock(root) if online and scope == "candles" else nullcontext():
                write_manual_report(path, {**request, "state": "RUNNING"})
                result = (expiry_sweep(root, now, h, (symbol, day), guard=guard) if scope == "candles"
                          else remove_optional_day(root, scope, day, now, h, guard=guard))
            if result.get("deleted_files", 0):
                result["last_removal_at"] = now.isoformat()
            result.setdefault("error", "")
        except BlockingIOError:
            result = {"state": "QUEUED", "error": "Historical partition busy; retrying next pass."}
        except (OSError, ValueError, TypeError, KeyError) as exc:
            result = {"state": "FAILED", "error": str(exc)[:500], "reclaimed_bytes": 0}
        write_manual_report(path, {**request, **result, "checked_at": now.isoformat()})
        return True


def sweep(root, binary, now, cursor, h, max_days=1):
    h["check_offline"](root / "run")
    with os.fdopen(os.open(root / "run/storage-days.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o640), "r+") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if expiry_enabled(root, h):
            expiry = expiry_sweep(root, now, h)
            if expiry["state"] != "NO_EXPIRED_DATA":
                return expiry
        rows = candidates(root, now, h)
        if not rows:
            return {"state": "NO_ELIGIBLE_DATA", "cursor": "", "reclaimed_bytes": 0, "processed_days": 0}
        # Scan once per stopped maintenance pass. Rotate the stable cursor;
        # never revisit the same candidate within this pass.
        index = next((i for i, row in enumerate(rows) if row[0] > cursor), 0)
        selected = (rows[index:] + rows[:index])[:max(1, min(8, max_days))]
        deadline = time.monotonic() + 12
        reports = []
        for key, source, date in selected:
            if reports and time.monotonic() >= deadline:
                break
            h["check_offline"](root / "run")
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
            except (OSError, ValueError, EOFError, subprocess.SubprocessError) as exc:
                report["error"] = str(exc)[:500]
            reports.append(report)
        # Keep the existing last-candidate report contract and a bounded
        # aggregate of verified savings for the entire pass.
        report = reports[-1]
        report["processed_days"] = len(reports)
        report["eligible_candidates_at_scan"] = len(rows)
        report["retired_days"] = sum(item["state"] == "RETIRED_WITH_VERIFIED_BACKUP" for item in reports)
        report["reclaimed_bytes"] = sum(item.get("reclaimed_bytes", 0) for item in reports)
        report["states"] = {state: sum(item["state"] == state for item in reports)
                            for state in sorted({item["state"] for item in reports})}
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
        local_gzip = Path(str(source) + ".gz")
        gzip_info = None
        ref_info = h["identity"](reference.lstat())
        ref = json.loads(read_small(reference, h, 4096))
        if not isinstance(ref, dict) or ref.get("schema") != "QNEXT.HISTORY.RETIRED/1":
            raise ValueError("invalid retired reference")
        backup = backup_path(root, source, h)
        with h["regular_open"](backup) as packed:
            backup_info = h["identity"](os.fstat(packed.fileno()))
            sha, size = bounded_digest(packed)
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
                        base_sha, base_size = bounded_digest(decoded, output, limit=MAX_BYTES)
                    if os.path.lexists(local_gzip):
                        # A crash after publishing a reference but before unlink
                        # can leave the original gzip. Accept only exact content.
                        with h["regular_open"](local_gzip) as local:
                            gzip_info = h["identity"](os.fstat(local.fileno()))
                            if gzip_digest(local) != (base_sha, base_size):
                                raise ValueError("unexpected local gzip base; manual review required")
                            h["stable"](local_gzip, local, gzip_info)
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
                            # Bound the complete restored partition, not
                            # only the archive. A large correction overlay
                            # must not publish unreadable history or remove
                            # the only active recovery reference.
                            bounded_digest(overlay, output, limit=MAX_BYTES - base_size)
                            h["stable"](source, overlay, overlay_info)
                    output.flush()
                    os.fchmod(output.fileno(), 0o640)
                    os.fsync(output.fileno())
                h["check_offline"](root / "run")
                h["stable"](backup, packed, backup_info)
                if h["identity"](reference.lstat()) != ref_info:
                    raise ValueError("reference changed during restore")
                if gzip_info is not None and h["identity"](local_gzip.lstat()) != gzip_info:
                    raise ValueError("local gzip changed during restore")
                if gzip_info is None and os.path.lexists(local_gzip):
                    raise ValueError("local gzip appeared during restore")
                if overlay_exists:
                    if h["identity"](source.lstat()) != overlay_info:
                        raise ValueError("overlay changed during restore")
                    os.replace(temp, source)
                    h["sync_directory"](parent)
                else:
                    h["publish_no_replace"](temp, source)
                if gzip_info is not None:
                    if h["identity"](local_gzip.lstat()) != gzip_info:
                        raise ValueError("local gzip changed during restore")
                    local_gzip.unlink()
                    h["sync_directory"](parent)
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
    if str(binary) == "--activate-permanent":
        print(json.dumps(activate_permanent_history(
            root, h, sys.argv[3:] == ["--offline-confirmed"],
            supervisor_owned=sys.argv[3:] == ["--supervisor-owned"])))
        return
    if str(binary) == "--restore-day":
        print(json.dumps(restore_day(root, sys.argv[3], h)))
        return
    run = h["safe_directory"](root, ("run",))
    status = run / "candle-retirement.json"
    if status.is_symlink():
        raise ValueError("unsafe status file")
    now = dt.datetime.now(dt.timezone.utc)
    if len(sys.argv) == 3 and str(binary) == "--manual-online":
        manual_remove_pass(root, now, h, online=True, schedule_daily=True)
        return
    if manual_remove_pass(root, now, h, schedule_daily=True):
        return
    previous = {}
    if status.exists():
        if now.timestamp() - status.stat().st_mtime < 900:
            return
        previous = json.loads(read_small(status, h, 65536))
    cursor = previous.get("cursor", "") if isinstance(previous, dict) else ""
    try:
        report = sweep(root, binary, now, cursor, h, max_days=8)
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
