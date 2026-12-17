"""Compare read-only staging reports, rejecting inadequate or mismatched workloads.

Cumulative server histograms are not browser chart paint latency.
An inconclusive comparison never certifies a deployment.
"""
import argparse
import json
import math
from pathlib import Path

from qnext_phase4_baseline import LATENCIES, IO_COUNTERS


def positive(x):
    return isinstance(x, (int, float)) and not isinstance(x, bool) and math.isfinite(x) and x > 0


def compare(before, after, growth=0.15, workload_tolerance=0.20):
    issues, failures, metrics = [], [], {}
    for label, report in (("baseline", before), ("candidate", after)):
        if report.get("schema") != "qnext-phase4-staging-baseline-v1" or report.get("expected_commit_matched") is not True:
            issues.append(label + ": report identity not verified")
        if not positive(report.get("elapsed_seconds")) or not positive(report.get("provider_observations_delta")):
            issues.append(label + ": insufficient live activity")
        for name in LATENCIES:
            sample = report.get("latencies", {}).get(name, {})
            if not positive(sample.get("new_samples")) or sample["new_samples"] < 100:
                issues.append(label + ": insufficient new samples for " + name)
        for counter in ("persistence.errors", "capture.errors", "capture.dropped"):
            value = report.get("error_deltas", {}).get(counter)
            if not finite_nonnegative(value):
                issues.append(label + ": missing or reset " + counter)
            elif value > 0:
                (failures if label == "candidate" else issues).append(label + ": " + counter + " increased during sampling")
        if not report.get("process"):
            issues.append(label + ": process CPU/RSS not measured")
        slow = report.get("counter_deltas", {}).get("slow_disconnects_delta")
        if not finite_nonnegative(slow):
            issues.append(label + ": missing or reset slow disconnects")
        elif slow > 0:
            (failures if label == "candidate" else issues).append(label + ": slow disconnects increased")
    if not issues:
        rates = [r["provider_observations_delta"] / r["elapsed_seconds"] for r in (before, after)]
        if abs(rates[1] / rates[0] - 1) > workload_tolerance:
            issues.append("provider tick rates are not comparable")
        for name in ("subscribers", "active_streams", "websocket_connections"):
            values = [r.get("workload", {}).get(endpoint, {}).get(name)
                      for r in (before, after) for endpoint in ("first_broker", "last_broker")]
            if not all(finite_nonnegative(v) and v == int(v) for v in values) or any(v != values[0] for v in values):
                issues.append("workload differs or varies: " + name)
        if not positive(before["workload"]["first_broker"].get("subscribers")):
            issues.append("no live subscribers; socket latency not certifiable")
    if not issues:
        checks = [(key, before["process"].get(key), after["process"].get(key))
                  for key in ("cpu_percent_one_core", "rss_bytes_peak_sampled")]
        checks += [(name + ".cumulative_p95_us", before["latencies"][name].get("latest_p95_us"),
                    after["latencies"][name].get("latest_p95_us")) for name in LATENCIES]
        for name, old, new in checks:
            if not positive(old) or not positive(new):
                issues.append("missing/nonpositive measurement: " + name)
                continue
            change = new / old - 1
            metrics[name] = {"baseline": old, "candidate": new, "change_pct": round(100 * change, 2)}
            if change > growth:
                failures.append(name + ": growth exceeds reviewed tolerance")
    return {"status": "FAIL" if failures else "INCONCLUSIVE" if issues else "PASS",
            "failures": failures, "inconclusive": issues, "metrics": metrics,
            "scope": "server CPU/RSS and cumulative sampled latency only; browser paint and live continuity require separate checks"}


def finite_nonnegative(value):
    return isinstance(value, (int, float)) and not isinstance(value, bool) and math.isfinite(value) and value >= 0


def compare_ga(before, after, baseline_commit, candidate_commit, growth=0.15, require_io=False):
    """Strict GA acceptance, not a browser or independent-storage certification."""
    import re
    result = compare(before, after, growth)
    issues, failures, metrics = result["inconclusive"], result["failures"], result["metrics"]
    if (not all(isinstance(c, str) and re.fullmatch(r"[0-9a-f]{40}", c)
                for c in (baseline_commit, candidate_commit)) or baseline_commit == candidate_commit):
        issues.append("two distinct full Market Core commit IDs are required")
    rates, means = [], []
    for label, report, commit in (("baseline", before, baseline_commit), ("candidate", after, candidate_commit)):
        if report.get("commit") != commit:
            issues.append(label + ": exact Market Core identity mismatch")
        if not positive(report.get("elapsed_seconds")) or report["elapsed_seconds"] < 60:
            issues.append(label + ": live evidence window shorter than 60 seconds")
        samples = report.get("window", {}).get("samples")
        if not finite_nonnegative(samples) or samples < 3:
            issues.append(label + ": insufficient telemetry samples")
        counts = report.get("http_bars", {}).get("counter_deltas", {})
        values = [counts.get(k) for k in ("started", "completed", "client_errors", "server_errors", "total_duration_us")]
        if not all(finite_nonnegative(v) for v in values):
            issues.append(label + ": missing/reset REST counters")
        else:
            started, completed, client_errors, server_errors, duration = values
            if client_errors + server_errors > completed:
                issues.append(label + ": inconsistent REST counters")
            successful = completed - client_errors - server_errors
            if successful < 100 or started < 100 or not positive(duration) or not positive(report.get("elapsed_seconds")):
                issues.append(label + ": insufficient successful REST workload")
            else:
                rates.append(successful / report["elapsed_seconds"])
                means.append(duration / completed)
            if server_errors > 0:
                (failures if label == "candidate" else issues).append(label + ": REST server errors")
        for key in ("websocket_opened_delta", "websocket_write_errors_delta", "dropped_forming_delta"):
            v = report.get("counter_deltas", {}).get(key)
            if not finite_nonnegative(v):
                issues.append(label + ": missing/reset " + key)
            elif key != "websocket_opened_delta" and v > 0:
                (failures if label == "candidate" else issues).append(label + ": " + key + " increased")
        peak = report.get("persistence_peak_sampled", {})
        if not all(finite_nonnegative(peak.get(k)) for k in ("queued", "pending", "flush_lag_ms", "oldest_pending_age_ms")):
            issues.append(label + ": missing sampled persistence peaks")
        elif max(peak["flush_lag_ms"], peak["oldest_pending_age_ms"]) >= 30000:
            (failures if label == "candidate" else issues).append(label + ": sampled persistence lag exceeded gate")
    if len(rates) == 2:
        if abs(rates[1] / rates[0] - 1) > 0.20:
            issues.append("Successful REST completion rates are not comparable")
        else:
            change = means[1] / means[0] - 1
            metrics["rest_bars.mean_handler_us"] = {"baseline": means[0], "candidate": means[1],
                                                    "change_pct": round(100 * change, 2)}
            if change > growth:
                failures.append("REST mean handler duration exceeds reviewed tolerance")
    if require_io:
        for key in IO_COUNTERS:
            field = key + "_delta"
            amounts = [report.get("process", {}).get("io", {}).get(field) for report in (before, after)]
            elapsed = [report.get("elapsed_seconds") for report in (before, after)]
            if not all(finite_nonnegative(v) for v in amounts) or not all(positive(v) for v in elapsed):
                issues.append("missing/reset process I/O evidence: " + field)
                continue
            old, new = (v / t for v, t in zip(amounts, elapsed))
            # A zero baseline cannot establish a meaningful relative threshold.
            change = new / old - 1 if old > 0 else 0 if new == 0 else None
            metrics["process.io." + key + "_per_second"] = {
                "baseline": old, "candidate": new,
                "change_pct": round(100 * change, 2) if change is not None else None}
            if change is None:
                issues.append("zero baseline with positive candidate process I/O: " + key)
            elif change > growth:
                failures.append("process I/O growth exceeds reviewed tolerance: " + key)
    result["status"] = "FAIL" if failures else "INCONCLUSIVE" if issues else "PASS"
    result["scope"] = ("GA server-only comparison; sampled persistence peaks, REST handler time and WSS counters. "
                       "Browser paint, feed recovery and independent-disk crash durability require separate evidence.")
    if require_io:
        result["scope"] += " Linux process I/O counter rates included; not physical-device throughput or latency."
    return result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("baseline", type=Path)
    p.add_argument("candidate", type=Path)
    p.add_argument("--max-growth", type=float, default=0.15)
    p.add_argument("--ga-strict", action="store_true")
    p.add_argument("--require-io", action="store_true", help="Require comparable Linux process I/O rates with GA evidence")
    p.add_argument("--baseline-commit")
    p.add_argument("--candidate-commit")
    args = p.parse_args()
    if not 0 <= args.max_growth <= 1:
        p.error("--max-growth must be 0..1")
    before, after = json.loads(args.baseline.read_text()), json.loads(args.candidate.read_text())
    if args.require_io and not args.ga_strict:
        p.error("--require-io requires --ga-strict")
    if args.ga_strict:
        if not args.baseline_commit or not args.candidate_commit:
            p.error("--ga-strict requires both exact Market Core commit IDs")
        result = compare_ga(before, after, args.baseline_commit, args.candidate_commit, args.max_growth, require_io=args.require_io)
    else:
        result = compare(before, after, args.max_growth)
    print(json.dumps(result, indent=2, sort_keys=True))
    return {"PASS": 0, "FAIL": 1, "INCONCLUSIVE": 2}[result["status"]]


if __name__ == "__main__":
    raise SystemExit(main())
