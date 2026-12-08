"""Bounded, opt-in offline quarantine of dormant intelligence data.

Called by the supervisor with its lifecycle lock held. Never purges, never
stops a service, and never changes a production or certified model.
"""
from __future__ import annotations

import argparse
import datetime as dt
import json
import os
from pathlib import Path
import stat
import tempfile

from . import storage_cleanup as cleanup


def _idle(entries, now, days):
    cutoff = int((now.timestamp() - days * 86400) * 1_000_000_000)
    return bool(entries) and all(row[4] <= cutoff and row[5] <= cutoff for row in entries)


def _days(policy, field):
    value = policy.get(field)
    if value is None:
        return None
    if type(value) is not int or value not in (30, 90):
        raise ValueError("invalid intelligence retention policy")
    return value


def sweep(root: Path, policy, now):
    storage = cleanup._directory(root / "storage")
    cleanup._offline(storage)
    run = cleanup._directory(root / "run")
    # Do not invalidate any queued training or Shadow-Live observation.
    for name in ("intelligence-request.json", "intelligence-lab-request.json"):
        if (run / name).exists() or (run / name).is_symlink():
            return {"state": "QUEUED_WORK"}
    inbox = run / "intelligence-lab-shadow-inbox"
    if inbox.is_symlink() or (inbox.exists() and any(inbox.iterdir())):
        return {"state": "QUEUED_SHADOW_WORK"}
    report = {"state": "COMPLETE", "quant": {"state": "DISABLED"},
              "lab": {"state": "DISABLED"}, "reclaimed_bytes": 0}
    for scope, field, name in (("quant", "quant_quarantine_days", "intelligence"),
                               ("lab", "lab_quarantine_days", "intelligence-lab")):
        days = _days(policy, field)
        if days is None:
            continue
        active = storage / name
        report[scope] = {"state": "NO_ELIGIBLE_DATA"}
        if not active.exists():
            continue
        cleanup._directory(active)
        if scope == "quant":
            targets = cleanup._targets(active, scope, "")
            # Reset a complete dormant generation, never only part of a join.
            if {item.name for item in targets} != set(cleanup.QUANT_FILES):
                continue
            if not _idle(cleanup._entries(active, targets), now, days):
                continue
            key = ""
        else:
            experiments = active / "experiments"
            if not experiments.exists():
                continue
            cleanup._directory(experiments)
            key = None
            for i, experiment in enumerate(experiments.iterdir()):
                if i >= 200:
                    report[scope] = {"state": "SCAN_BOUND"}
                    break
                if experiment.is_symlink() or not experiment.is_dir():
                    continue
                try:
                    manifest = cleanup._read_json(experiment / "manifest.json")
                    if manifest.get("lifecycle_state") != "RETIRED":
                        continue
                    targets = cleanup._targets(active, scope, experiment.name)
                    if _idle(cleanup._entries(active, targets), now, days):
                        key = experiment.name
                        break
                except (OSError, ValueError, AttributeError):
                    continue
            if key is None:
                continue
        plan = cleanup.preview(active, scope, key)
        # Recheck inactivity after preview; the preview token checks every
        # file identity again inside the existing offline quarantine routine.
        targets = cleanup._targets(active, scope, key)
        if not _idle(cleanup._entries(active, targets), now, days):
            report[scope] = {"state": "CHANGED"}
            continue
        result = cleanup.quarantine(active, scope, key, plan["preview_token"],
                                    "RESET INTELLIGENCE DATA")
        report[scope] = {"state": "QUARANTINED", **result}
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("private_root", type=Path)
    args = parser.parse_args()
    root = args.private_root
    if root.is_symlink() or root.resolve(strict=True) == Path("/"):
        raise ValueError("unsafe private root")
    root = root.resolve(strict=True)
    path = root / "config/storage-policy.json"
    if path.is_symlink() or path.parent.is_symlink() or not path.is_file():
        return
    if path.stat().st_size > 8192:
        raise ValueError("storage policy exceeds limit")
    policy = json.loads(path.read_text())
    if not isinstance(policy, dict) or policy.get("schema") != "QNEXT.STORAGE.POLICY/1":
        raise ValueError("invalid storage policy")
    if all(_days(policy, key) is None for key in ("quant_quarantine_days", "lab_quarantine_days")):
        return
    now = dt.datetime.now(dt.timezone.utc)
    run = cleanup._directory(root / "run")
    status = run / "intelligence-retention.json"
    if status.is_symlink():
        raise ValueError("unsafe status path")
    if status.exists() and now.timestamp() - status.stat().st_mtime < 3600:
        return
    try:
        report = sweep(root, policy, now)
    except Exception as exc:
        report = {"state": "FAILED", "error": str(exc)[:500]}
    report["checked_at"] = now.isoformat()
    fd, name = tempfile.mkstemp(prefix=".intelligence-retention-", dir=run)
    try:
        with os.fdopen(fd, "w") as handle:
            json.dump(report, handle)
            handle.flush()
            os.fchmod(handle.fileno(), 0o640)
            os.fsync(handle.fileno())
        os.replace(name, status)
    finally:
        Path(name).unlink(missing_ok=True)


if __name__ == "__main__":
    main()
