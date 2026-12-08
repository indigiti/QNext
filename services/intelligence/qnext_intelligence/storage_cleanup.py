"""Explicit offline intelligence data reset. No automatic permanent deletion."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import uuid

QUANT_FILES = ("features.jsonl", "predictions.jsonl", "outcomes.jsonl")
LAB_ALLOWED = {"EXPERIMENT", "BACKTESTED", "RETIRED"}
MAX_ENTRIES = 10000


def _directory(path: Path) -> Path:
    if path.is_symlink() or not path.is_dir():
        raise ValueError("unsafe or missing directory")
    return path


def _file_info(path: Path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise ValueError("unsafe or linked file")
    return info


def _read_json(path: Path):
    info = _file_info(path)
    if info.st_size > 1024 * 1024:
        raise ValueError("metadata exceeds limit")
    with path.open("r", encoding="utf-8") as handle:
        return json.load(handle)


def _roots(root: Path, scope: str):
    if scope not in {"quant", "lab"}:
        raise ValueError("unknown cleanup scope")
    if root.parent.parent.is_symlink():
        raise ValueError("linked private root")
    storage = _directory(root.parent)
    expected = "intelligence" if scope == "quant" else "intelligence-lab"
    if root.name != expected or storage.name != "storage":
        raise ValueError("unexpected intelligence storage root")
    if root.is_symlink():
        raise ValueError("linked storage root")
    return storage, expected


def _targets(root: Path, scope: str, experiment_id: str):
    _roots(root, scope)
    if not root.exists():
        return []
    _directory(root)
    if scope == "quant":
        return [root / name for name in QUANT_FILES
                if (root / name).exists() or (root / name).is_symlink()]
    if not re.fullmatch(r"[A-Za-z0-9._:-]{1,96}", experiment_id) or experiment_id in {".", ".."}:
        raise ValueError("select one valid experiment ID")
    experiment = _directory(_directory(root / "experiments") / experiment_id)
    manifest = _read_json(experiment / "manifest.json")
    if (manifest.get("schema") != "QNEXT.INTELLIGENCE.LAB/1"
            or manifest.get("experiment_id") != experiment_id
            or manifest.get("lifecycle_state") not in LAB_ALLOWED):
        raise ValueError("active Shadow, certified or unknown experiment is protected")
    # Also preserve retired experiments that previously passed certification.
    results = experiment / "results"
    if results.is_symlink() or (results / "shadow.json").exists() or (results / "shadow.json").is_symlink() or (experiment / "shadow").exists() or (experiment / "shadow").is_symlink():
        raise ValueError("experiment contains Shadow-Live history; protected")
    return [experiment]


def _entries(root: Path, targets):
    records = []
    device = root.stat().st_dev

    def visit(path):
        if len(records) >= MAX_ENTRIES:
            raise ValueError("cleanup preview exceeds bounded entry count")
        info = path.lstat()
        if info.st_dev != device or path.is_symlink():
            raise ValueError("linked or mounted data is protected")
        if stat.S_ISDIR(info.st_mode):
            records.append([str(path.relative_to(root)), 0, 0, info.st_ino, info.st_mtime_ns, info.st_ctime_ns])
            for child in sorted(path.iterdir()):
                visit(child)
        else:
            info = _file_info(path)
            records.append([str(path.relative_to(root)), info.st_size, info.st_blocks * 512,
                            info.st_ino, info.st_mtime_ns, info.st_ctime_ns])

    for target in targets:
        visit(target)
    return records


def preview(root: Path, scope: str, experiment_id: str = ""):
    targets = _targets(root, scope, experiment_id)
    entries = _entries(root, targets) if targets else []
    token = hashlib.sha256(json.dumps([scope, experiment_id, entries], separators=(",", ":")).encode()).hexdigest()
    return {"scope": scope, "experiment_id": experiment_id,
            "targets": [str(p.relative_to(root)) for p in targets],
            "allocated_bytes": sum(row[2] for row in entries),
            "entries": len(entries), "preview_token": token,
            "notice": "Quarantine removes data from active use but does not reclaim disk space."}


def _offline(storage: Path):
    run = _directory(storage.parent / "run")
    desired = run / "desired-state"
    _file_info(desired)
    if desired.read_text().strip() != "stopped":
        raise ValueError("stop QNext before resetting intelligence data")
    for name in ("market-core.pid", "data-collector.pid"):
        path = run / name
        if path.exists() or path.is_symlink():
            _file_info(path)
            pid = path.read_text().strip()
            if not pid.isdigit() or int(pid) <= 1:
                raise ValueError("invalid runtime PID")
            try:
                os.kill(int(pid), 0)
            except ProcessLookupError:
                continue
            raise ValueError("runtime is still active")


def _write_manifest(path: Path, value):
    with path.open("x", encoding="utf-8") as handle:
        json.dump(value, handle)
        handle.flush()
        os.fsync(handle.fileno())


def quarantine(root: Path, scope: str, experiment_id: str, token: str, confirm: str, *, isolated_lab: bool = False):
    if confirm != "RESET INTELLIGENCE DATA":
        raise ValueError("explicit reset confirmation required")
    storage, expected = _roots(root, scope)
    if isolated_lab:
        if scope != "lab":
            raise ValueError("isolated removal is Lab-only")
        # The only live exception is a single dormant Lab experiment under
        # the same supervisor lock that serializes Lab actions and Shadow work.
        run = _directory(storage.parent / "run")
        lock = _directory(run / "supervisor.lock")
        owner = lock / "pid"
        _file_info(owner)
        if owner.read_text().strip() != str(os.getppid()):
            raise ValueError("isolated removal requires the owning supervisor")
    else:
        _offline(storage)
    report = preview(root, scope, experiment_id)
    if report["preview_token"] != token or not report["targets"]:
        raise ValueError("data changed or no data selected; repeat preview")
    base = storage / "intelligence-quarantine"
    base.mkdir(mode=0o750, exist_ok=True)
    _directory(base)
    batch = base / uuid.uuid4().hex
    batch.mkdir(mode=0o750)
    manifest = {"schema": "QNEXT.INTELLIGENCE.CLEANUP/1", "scope": scope,
                "root_name": expected, "targets": report["targets"], "experiment_id": experiment_id}
    _write_manifest(batch / "manifest.json", manifest)
    moved = []
    try:
        for relative in report["targets"]:
            source = root / relative
            destination = batch / source.name
            source.rename(destination)
            moved.append((source, destination))
    except Exception:
        for source, destination in reversed(moved):
            if not source.exists() and destination.exists():
                destination.rename(source)
        raise
    return {**report, "batch_id": batch.name, "reclaimed_bytes": 0,
            "notice": "Quarantined; restore before reusing these historical datasets. No disk space reclaimed."}


def restore(root: Path, scope: str, batch_id: str, confirm: str):
    if confirm != "RESTORE INTELLIGENCE DATA" or not isinstance(batch_id, str) or not re.fullmatch(r"[0-9a-f]{32}", batch_id):
        raise ValueError("explicit restore confirmation and batch ID required")
    storage, expected = _roots(root, scope)
    _offline(storage)
    batch = _directory(_directory(storage / "intelligence-quarantine") / batch_id)
    manifest = _read_json(batch / "manifest.json")
    if manifest.get("schema") != "QNEXT.INTELLIGENCE.CLEANUP/1" or manifest.get("scope") != scope or manifest.get("root_name") != expected:
        raise ValueError("quarantine scope mismatch")
    targets = manifest.get("targets")
    if not isinstance(targets, list) or not targets or any(not isinstance(item, str) for item in targets):
        raise ValueError("invalid quarantine manifest")
    if scope == "quant":
        if len(set(targets)) != len(targets) or not set(targets).issubset(QUANT_FILES):
            raise ValueError("invalid Quant restore targets")
        # A new training generation cannot be mixed with the archived trio.
        if any((root / name).exists() or (root / name).is_symlink() for name in QUANT_FILES):
            raise ValueError("active training data exists; reset it separately first")
    else:
        experiment = manifest.get("experiment_id", "")
        if not isinstance(experiment, str) or not re.fullmatch(r"[A-Za-z0-9._:-]{1,96}", experiment) or experiment in {".", ".."} or targets != ["experiments/" + experiment]:
            raise ValueError("invalid Lab restore target")
    _directory(root)
    pairs = []
    for relative in targets:
        destination = root / relative
        _directory(destination.parent)
        source = batch / destination.name
        if destination.exists() or destination.is_symlink():
            raise ValueError("restore would overwrite active data")
        _entries(batch, [source])
        pairs.append((source, destination))
    moved = []
    try:
        for source, destination in pairs:
            source.rename(destination)
            moved.append((source, destination))
    except Exception:
        for source, destination in reversed(moved):
            if not source.exists() and destination.exists():
                destination.rename(source)
        raise
    return {"scope": scope, "batch_id": batch_id, "restored": targets,
            "notice": "Restored without overwriting active data."}


def purge(root: Path, scope: str, batch_id: str, confirm: str):
    if confirm != "PURGE BACKED UP INTELLIGENCE DATA" or not isinstance(batch_id, str) or not re.fullmatch(r"[0-9a-f]{32}", batch_id):
        raise ValueError("explicit backup and permanent purge confirmation required")
    storage, expected = _roots(root, scope)
    _offline(storage)
    batch = _directory(_directory(storage / "intelligence-quarantine") / batch_id)
    manifest = _read_json(batch / "manifest.json")
    if manifest.get("schema") != "QNEXT.INTELLIGENCE.CLEANUP/1" or manifest.get("scope") != scope or manifest.get("root_name") != expected:
        raise ValueError("quarantine scope mismatch")
    targets = manifest.get("targets")
    if not isinstance(targets, list) or not targets or any(not isinstance(item, str) for item in targets):
        raise ValueError("invalid quarantine manifest")
    if scope == "quant":
        if len(set(targets)) != len(targets) or not set(targets).issubset(QUANT_FILES):
            raise ValueError("invalid Quant purge targets")
    else:
        experiment = manifest.get("experiment_id", "")
        if not isinstance(experiment, str) or not re.fullmatch(r"[A-Za-z0-9._:-]{1,96}", experiment) or experiment in {".", ".."} or targets != ["experiments/" + experiment]:
            raise ValueError("invalid Lab purge target")
    names = {Path(relative).name for relative in targets}
    if {p.name for p in batch.iterdir()} != names | {"manifest.json"}:
        raise ValueError("batch is incomplete, restored or contains unexpected files")
    entries = _entries(batch, list(batch.iterdir()))
    # Only the isolated, explicitly selected quarantine batch can be deleted.
    # External backup and offline job suspension are operator attestations.
    if not shutil.rmtree.avoids_symlink_attacks:
        raise ValueError("safe recursive deletion unavailable")
    shutil.rmtree(batch)
    return {"scope": scope, "batch_id": batch_id,
            "removed_allocated_bytes": sum(row[2] for row in entries),
            "notice": "Quarantined batch permanently removed. Refresh disk inventory to measure actual reclaimed space."}


def process_cleanup(root: Path, scope: str, payload):
    action = payload.get("operation")
    experiment = payload.get("experimentId", "")
    if not isinstance(experiment, str):
        raise ValueError("invalid experiment ID")
    if action == "preview":
        return preview(root, scope, experiment)
    if action == "quarantine":
        return quarantine(root, scope, experiment, payload.get("previewToken", ""), payload.get("confirm", ""))
    if action == "restore":
        return restore(root, scope, payload.get("batchId", ""), payload.get("confirm", ""))
    if action == "purge":
        return purge(root, scope, payload.get("batchId", ""), payload.get("confirm", ""))
    raise ValueError("unsupported cleanup operation")
