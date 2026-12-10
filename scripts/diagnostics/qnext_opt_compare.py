"""Measure unchanged reviewed workloads against the pre-OPT main commit.

Existing workloads must have identical benchmark bodies in both checkouts.
A new public-API-only benchmark is copied unchanged into the baseline.
Baseline-only changes may show no improvement; this is a regression gate,
not evidence of successful performance optimization.
"""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path

from qnext_certify_microbench import WORKLOADS, REPEATS, compare, parse, run

BASELINE = "28cad42a9ba1ec6e41a10c0ec5d6a64ada41b52e"
AP_BASELINE = "eb0b54f99c850aade624d243bcc176d16d1679f4"
ASSEMBLER_WORKLOAD = "BenchmarkOptAssemblerLiveTick"
ASSEMBLER_FILE = Path("services/market-core/internal/synthetic/opt_assembler_benchmark_test.go")
AP_HISTORY_WORKLOAD = "BenchmarkAPHistoricalCompressedWindow"
AP_HISTORY_FILE = Path("services/market-core/internal/history/ap_window_benchmark_test.go")


def benchmark_digest(root, name, package, filename):
    source = (root / "services/market-core/internal" / package / filename).read_text()
    marker = f"func {name}(b *testing.B) {{"
    if source.count(marker) != 1:
        raise ValueError(f"missing or ambiguous workload: {name}")
    return hashlib.sha256((marker + source.split(marker, 1)[1]).encode()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--ap-baseline", action="store_true", help="Compare exact release #195 source, not installed component identity")
    args = parser.parse_args()
    baseline, candidate, output = (p.resolve() for p in (args.baseline, args.candidate, args.output))
    if baseline == candidate:
        parser.error("separate checkouts required")
    output.mkdir(parents=True, exist_ok=True)
    roots = {"baseline": baseline, "candidate": candidate}
    commits = {label: run(["git", "rev-parse", "HEAD"], root).strip()
               for label, root in roots.items()}
    expected = AP_BASELINE if args.ap_baseline else BASELINE
    if commits["baseline"] != expected or commits["candidate"] == expected:
        parser.error("unexpected baseline or candidate identity")
    for root in roots.values():
        if run(["git", "status", "--porcelain"], root).strip():
            parser.error("clean checkouts required")
    # This standalone workload uses the same pre-OPT public assembler API.
    # Copy exact bytes only after validating both checkouts are clean.
    source = (candidate / ASSEMBLER_FILE).read_bytes()
    target = baseline / ASSEMBLER_FILE
    if args.ap_baseline:
        if not target.is_file() or target.read_bytes() != source:
            raise ValueError("release #195 assembler workload differs")
    else:
        if target.exists():
            raise ValueError("unexpected existing baseline assembler workload")
        target.write_bytes(source)
    WORKLOADS[ASSEMBLER_WORKLOAD] = ("synthetic", ASSEMBLER_FILE.name, ())
    if args.ap_baseline:
        # The standalone fixture uses the same existing history format/API
        # and helpers in both revisions; copy its exact reviewed source.
        target = baseline / AP_HISTORY_FILE
        if target.exists():
            raise ValueError("unexpected existing AP history workload")
        target.write_bytes((candidate / AP_HISTORY_FILE).read_bytes())
        WORKLOADS[AP_HISTORY_WORKLOAD] = ("history", AP_HISTORY_FILE.name, ())
    logs = {"baseline": [], "candidate": []}
    digests = {}
    for i, (name, (package, filename, _)) in enumerate(WORKLOADS.items()):
        left, right = (benchmark_digest(root, name, package, filename) for root in roots.values())
        if left != right:
            raise ValueError(f"benchmark body changed: {name}")
        digests[name] = left
        order = list(roots.items())
        if i % 2:
            order.reverse()
        for label, root in order:
            log = run(["go", "test", "./internal/" + package, "-run", "^$",
                       "-bench", "^" + name + "$", "-benchmem", "-count", str(REPEATS),
                       "-cpu", "4", "-benchtime", "300ms", "-timeout", "5m"],
                      root / "services/market-core")
            logs[label].append(log)
            (output / (label + ".txt")).write_text("\n".join(logs[label]))
    result = compare(*(parse("\n".join(logs[label])) for label in roots))
    result.update({"commits": commits, "benchmark_digests": digests,
                   "go_version": run(["go", "version"], candidate).strip(),
                   "cpu": 4, "scope": "Controlled Go microbenchmarks; not live tick-to-paint"})
    # A configuration-only change need not produce a gain, but missing or
    # invalid measurements and regressions are never waived.
    no_gain_only = result["inconclusive"] == ["no measured improvement of at least 10%"]
    result["regression_gate"] = "PASS" if result["status"] == "PASS" or no_gain_only else "FAIL"
    report = json.dumps(result, indent=2, sort_keys=True)
    (output / "comparison.json").write_text(report + "\n")
    print(report, flush=True)
    return 0 if result["regression_gate"] == "PASS" else 1


if __name__ == "__main__":
    raise SystemExit(main())
