#!/usr/bin/env python3
"""Opt-in, development-only Graphify pilot for committed QNext source."""
import argparse
import importlib.metadata
import json
import os
from pathlib import Path, PurePosixPath
import subprocess
import sys
import tempfile
import time
import shutil
import hashlib

VERSION = "0.9.129"
ROOTS = tuple(map(PurePosixPath, (
    "apps/workspace/src", "apps/ops-console/src", "apps/shared",
    "services/market-core/cmd", "services/market-core/internal",
    "services/ops-api/src", "services/ops-api/public",
    "services/intelligence/qnext_intelligence",
    "services/strategy-lab/qnext_strategy_lab",
)))
CONTEXT = set(map(PurePosixPath, (
    "services/market-core/go.mod", "apps/workspace/package.json",
    "apps/workspace/tsconfig.json", "apps/ops-console/package.json",
    "apps/ops-console/tsconfig.json", "services/intelligence/pyproject.toml",
)))
EXT = {".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".php"}
DENY = {"storage", "data", "logs", "node_modules", "vendor", "dist", "build",
        "coverage", "graphify-out", "secrets", "credentials", "fixtures",
        "__pycache__", "testdata", "generated"}
MAX_BYTES = 2 * 1024 * 1024
MAX_TOTAL = 64 * 1024 * 1024

def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args])

def select(repo, commit):
    for record in git(repo, "ls-tree", "-rlz", commit).split(b"\0"):
        if not record:
            continue
        meta, raw_path = record.split(b"\t", 1)
        mode, kind, oid, size = meta.decode().split()
        path = PurePosixPath(os.fsdecode(raw_path))
        if mode not in {"100644", "100755"} or kind != "blob":
            continue
        if path not in CONTEXT and not any(root in path.parents for root in ROOTS):
            continue
        if any(p.lower() in DENY or p.startswith(".") for p in path.parts):
            continue
        if (path not in CONTEXT and path.suffix.lower() not in EXT) or int(size) > MAX_BYTES:
            continue
        if any(x in path.stem.lower() for x in ("secret", "credential", "private_key")):
            continue
        yield path, oid, int(size)

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--repo", type=Path, default=Path.cwd())
    p.add_argument("--output", type=Path, required=True)
    p.add_argument("--ref", default="HEAD")
    p.add_argument("--reuse-cache", type=Path, help="Trusted prior pilot output, AST cache only")
    p.add_argument("--run", action="store_true", help="Run approved local extraction; default is inventory only")
    args = p.parse_args()
    repo = Path(os.fsdecode(git(args.repo, "rev-parse", "--show-toplevel")).strip()).resolve()
    out = args.output.resolve()
    if out == repo or repo in out.parents or out in repo.parents or out.exists():
        p.error("output must be a new directory outside the repository")
    commit = git(repo, "rev-parse", "--verify", "--end-of-options", args.ref + "^{commit}").decode().strip()
    files = list(select(repo, commit))
    total = sum(x[2] for x in files)
    if not files or total > MAX_TOTAL:
        p.error("empty or oversized corpus")
    manifest = {"commit": commit, "files": [str(x[0]) for x in files], "bytes": total, "blobs": {str(path): oid for path, oid, _ in files}}
    print(json.dumps(manifest, indent=2))
    if not args.run:
        return
    try:
        version = importlib.metadata.version("graphifyy")
    except importlib.metadata.PackageNotFoundError:
        p.error("install reviewed Graphify in an isolated virtual environment first")
    if version != VERSION:
        p.error("expected graphifyy==" + VERSION)
    if args.reuse_cache:
        previous = args.reuse_cache.resolve()
        if repo == previous or repo in previous.parents:
            p.error("cache must be outside the checkout")
        prior = json.loads((previous / "pilot-manifest.json").read_text())
        if prior.get("graphify_version") != VERSION:
            p.error("cache version mismatch")
    with tempfile.TemporaryDirectory(prefix="qnext-graphify-") as tmp:
        stage = Path(tmp) / "source"
        stage.mkdir()
        home = Path(tmp) / "home"
        home.mkdir()
        for path, oid, _ in files:
            dest = stage.joinpath(*path.parts)
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(git(repo, "cat-file", "blob", oid))
        if args.reuse_cache:
            cache = previous / "graphify-out" / "cache" / "ast"
            if cache.is_dir():
                if cache.is_symlink() or any(x.is_symlink() for x in cache.rglob("*")):
                    p.error("symlink in cache")
                shutil.copytree(cache, stage / "graphify-out" / "cache" / "ast")
        env = {k: os.environ[k] for k in ("PATH", "LANG", "LC_ALL", "SYSTEMROOT") if k in os.environ}
        env.update(HOME=str(home), USERPROFILE=str(home), GRAPHIFY_BACKEND="none",
                   GRAPHIFY_QUERY_LOG_DISABLE="1", PYTHONNOUSERSITE="1")
        start = time.monotonic()
        subprocess.run([sys.executable, "-m", "graphify", "extract", ".", "--code-only",
                        "--max-workers", "2"], cwd=stage, env=env, check=True, timeout=900)
        graph = stage / "graphify-out" / "graph.json"
        if not graph.is_file():
            raise RuntimeError("Graphify did not produce graph.json")
        parsed = json.loads(graph.read_text(encoding="utf-8"))
        if not isinstance(parsed, dict) or not parsed.get("nodes"):
            raise RuntimeError("Graphify produced an empty or invalid graph")
        manifest.update(graphify_version=version, elapsed_seconds=round(time.monotonic()-start, 3),
                        nodes=len(parsed["nodes"]), graph_sha256=hashlib.sha256(graph.read_bytes()).hexdigest(),
                        cache_requested=bool(args.reuse_cache))
        out.mkdir(parents=True, exist_ok=False)
        shutil.copytree(graph.parent, out / "graphify-out")
        (out / "pilot-manifest.json").write_text(json.dumps(manifest, indent=2)+"\n", encoding="utf-8")

if __name__ == "__main__":
    main()
