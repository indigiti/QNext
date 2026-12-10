#!/usr/bin/env python3
"""Q10 bounded, host-local evidence report. GET only, no recovery or trading actions.

Checks a declared, completed window of chart-visible candles, not physical
JSONL records or exchange trade truth. Never creates subscriptions.
"""
from __future__ import annotations

import argparse
import json
import math
import os
from pathlib import Path
import re
import sys
import time
from urllib import error, parse, request

from qnext_phase4_baseline import require_loopback

FRAMES = {"5s": 5000, "1m": 60000}
MAX_SYMBOLS = 8
MAX_RESPONSE = 4 * 1024 * 1024
GOOD_QUALITY = {"GOOD", "RECOVERED"}


class NoRedirect(request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def client(base, timeout):
    # Do not follow an external redirect or honor a proxy environment variable.
    base = require_loopback(base)
    opener = request.build_opener(request.ProxyHandler({}), NoRedirect())

    def get(path, query=None):
        url = base + path
        if query:
            url += "?" + parse.urlencode(query)
        req = request.Request(url, headers={"Accept": "application/json"}, method="GET")
        with opener.open(req, timeout=timeout) as response:
            raw = response.read(MAX_RESPONSE + 1)
        if len(raw) > MAX_RESPONSE:
            raise ValueError("oversized diagnostic response")
        obj = json.loads(raw)
        if not isinstance(obj, dict):
            raise ValueError("expected JSON object")
        return obj

    return get


def integer(value):
    return type(value) is int and value >= 0


def finite(value):
    return type(value) in (int, float) and math.isfinite(value)


def sha(value):
    return isinstance(value, str) and re.fullmatch(r"[a-f0-9]{40}", value) is not None


def check(name, state, detail, **fields):
    return dict(check=name, status=state, detail=detail, **fields)


def outcome(rows):
    states = {r["status"] for r in rows}
    return "FAIL" if "FAIL" in states else "INCONCLUSIVE" if not rows or "INCONCLUSIVE" in states else "PASS"


def identity(manifest, expected_release, version):
    component = manifest.get("component_identity", {})
    core = component.get("market_core", {}) if isinstance(component, dict) else {}
    expected = core.get("source_commit") if isinstance(core, dict) else None
    if (manifest.get("schema") != "QNEXT.RELEASE/1" or not sha(expected_release)
            or not sha(expected) or not sha(manifest.get("commit"))
            or not sha(version.get("commit")) or not version.get("started_at")):
        return check("identity", "INCONCLUSIVE", "Missing exact release/component/process identity")
    if manifest["commit"] != expected_release or version["commit"] != expected:
        return check("identity", "FAIL", "Release or running component mismatch")
    return check("identity", "PASS", "Running Market Core matches supplied release manifest",
                 release_commit=expected_release, core_commit=expected)


def validate_window(start, end, now):
    if (not integer(start) or not integer(end) or start % 60000 or end % 60000
            or not 120000 <= end - start <= 1800000 or end > now - 30000
            or now - start > 31 * 86400000):
        raise ValueError("Select a completed, minute-aligned 2..30 minute window within the last 31 days, ending at least 30s ago")


def calendar_allows(payload, start, end):
    # Refuse unsupported/multiple/ambiguous session evidence, rather than infer
    # a fixed closing time. Caller selects a window within one regular session.
    windows = payload.get("windows")
    if (payload.get("session") != "regular" or not payload.get("version")
            or not isinstance(windows, list)):
        return False
    matches = [w for w in windows if isinstance(w, list) and len(w) == 2
               and all(integer(v) for v in w) and w[0] <= start < end <= w[1]]
    return len(matches) == 1


def candle_sample(payload, start, end, step):
    bars = payload.get("bars")
    expected = (end - start) // step
    if not isinstance(bars, list) or len(bars) > expected:
        raise ValueError("invalid or oversized candle list")
    seen = {}
    previous = -1
    degraded = 0
    for bar in bars:
        if not isinstance(bar, dict):
            raise ValueError("invalid candle object")
        at = bar.get("time")
        if not integer(at) or not start <= at < end or (at - start) % step or at <= previous:
            raise ValueError("duplicate, unsorted or out-of-window candle")
        if bar.get("final") is not True or not integer(bar.get("revision")):
            raise ValueError("non-final candle or invalid revision")
        if not all(finite(bar.get(k)) for k in ("open", "high", "low", "close", "volume")):
            raise ValueError("invalid OHLCV")
        if (bar["high"] < max(bar["open"], bar["low"], bar["close"])
                or bar["low"] > min(bar["open"], bar["high"], bar["close"]) or bar["volume"] < 0):
            raise ValueError("OHLCV invariant violated")
        degraded += bar.get("quality") not in GOOD_QUALITY
        seen[at] = bar
        previous = at
    return seen, expected - len(seen), degraded


def parity(source, synthetic):
    compared = unavailable = mismatches = 0
    for at in sorted(set(source) | set(synthetic)):
        a, b = source.get(at), synthetic.get(at)
        if not a or not b or any(x.get("volume_source") != "FUTURES_PROXY" or
                                 x.get("volume_status") != "OBSERVED" for x in (a, b)):
            unavailable += 1
            continue
        compared += 1
        if not math.isclose(a["volume"], b["volume"], rel_tol=0, abs_tol=0.00001):
            mismatches += 1
    state = "FAIL" if mismatches else "INCONCLUSIVE" if unavailable or not compared else "PASS"
    return check("chart_volume_parity", state,
                 "Observed futures-proxy API values only; REST overlays can conceal persisted/publication differences",
                 compared=compared, unavailable=unavailable, mismatches=mismatches)


def recovery_evidence(feed):
    recovery = feed.get("gap_recovery")
    if not isinstance(recovery, dict) or not all(integer(recovery.get(k)) for k in ("attempts", "successes", "failures")):
        return check("recovery", "INCONCLUSIVE", "Recovery counters unavailable")
    attempts, successes, failures = (recovery[k] for k in ("attempts", "successes", "failures"))
    if attempts != successes + failures:
        return check("recovery", "INCONCLUSIVE", "Inconsistent recovery counters")
    return check("recovery", "INCONCLUSIVE",
                 "Cumulative recovery evidence only; no controlled recovery drill or repair authorization",
                 attempts=attempts, successes=successes, failures=failures,
                 exact_tick_replay=recovery.get("exact_tick_replay") is True,
                 automatic_repair_authorized=False)


def inspect(get, manifest, expected_release, instruments, start, end, now, storage_root=None):
    validate_window(start, end, now)
    if (not 1 <= len(instruments) <= MAX_SYMBOLS or len(set(instruments)) != len(instruments)
            or any(not isinstance(i, str) or not i or len(i) > 128 for i in instruments)):
        raise ValueError("Supply 1..8 distinct canonical instrument IDs")
    rows = []
    report = {"schema": "QNEXT.LOCAL.ACCEPTANCE/1", "scope": "declared instrument/window chart API evidence",
              "window": {"from_ms": start, "to_ms": end}, "instrument_ids": instruments,
              "generated_at_ms": now, "checks": rows, "full_live_certification": False}
    try:
        version = get("/version")
        rows.append(identity(manifest, expected_release, version))
        if rows[-1]["status"] != "PASS":
            report["status"] = outcome(rows)
            return report
        feed = get("/api/v1/feed-status")
        catalog = get("/api/v1/symbols").get("symbols")
        if not isinstance(catalog, list):
            raise ValueError("catalog unavailable")
    except (OSError, ValueError, error.URLError):
        rows.append(check("preflight", "INCONCLUSIVE", "Local identity, feed or catalog unavailable"))
        report["status"] = outcome(rows)
        return report

    # Visible catalog membership is not a proof that every enabled feed is
    # represented. Do not silently expand the scope into a large scan.
    ids = {row.get("instrument_id") for row in catalog if isinstance(row, dict)}
    samples = {}
    for instrument in instruments:
        if instrument not in ids:
            rows.append(check("catalog", "FAIL", "Requested instrument absent", instrument_id=instrument))
            continue
        query = {"instrument_id": instrument, "from_ms": start, "to_ms": end}
        try:
            if not calendar_allows(get("/api/v1/calendar", query), start, end):
                rows.append(check("calendar", "INCONCLUSIVE", "Window not certified within one regular session", instrument_id=instrument))
                continue
        except (OSError, ValueError, error.URLError):
            rows.append(check("calendar", "INCONCLUSIVE", "Calendar inaccessible", instrument_id=instrument))
            continue
        for tf, step in FRAMES.items():
            try:
                payload = get("/api/v1/bars", dict(query, timeframe=tf, limit=(end-start)//step))
            except (OSError, ValueError, error.URLError):
                rows.append(check("coverage", "INCONCLUSIVE", "Candle endpoint unavailable", instrument_id=instrument, timeframe=tf))
                continue
            try:
                seen, missing, degraded = candle_sample(payload, start, end, step)
            except ValueError as exc:
                rows.append(check("coverage", "FAIL", str(exc), instrument_id=instrument, timeframe=tf))
                continue
            rows.append(check("coverage", "FAIL" if missing else "INCONCLUSIVE" if degraded else "PASS",
                              "Final chart-visible candle slots; not physical disk integrity",
                              instrument_id=instrument, timeframe=tf, observed=len(seen), missing=missing, degraded=degraded))
            samples[instrument, tf] = seen

    # Use actual configured NIFTY IDs; do not infer source relations from ticker
    # spelling. SYN+ exact ID is discovered by exact catalog ticker.
    source = feed.get("nifty_instrument_id")
    syn = feed.get("synthetic_instrument_id")
    plus = [r.get("instrument_id") for r in catalog if isinstance(r, dict)
            and r.get("ticker") == "NIFTY-SYN+"]
    for target in (syn, plus[0] if len(plus) == 1 else None):
        if not isinstance(target, str) or target not in instruments:
            continue
        for tf in FRAMES:
            if not isinstance(source, str) or (source, tf) not in samples or (target, tf) not in samples:
                row = check("chart_volume_parity", "INCONCLUSIVE", "Source/target sample unavailable")
            else:
                row = parity(samples[source, tf], samples[target, tf])
            rows.append(dict(row, instrument_id=target, timeframe=tf))

    # Recovery evidence is advisory and cannot grant permission to restart or
    # reconstruct seconds. Keep it outside scoped candle verdict.
    report["recovery"] = recovery_evidence(feed)
    if storage_root is not None:
        try:
            fs = os.statvfs(storage_root)
            total, free = fs.f_blocks * fs.f_frsize, fs.f_bavail * fs.f_frsize
            report["storage"] = {"status": "OBSERVED" if total > 0 else "INCONCLUSIVE",
                                 "total_bytes": total, "available_bytes": free,
                                 "deletion_authorized": False}
        except OSError:
            report["storage"] = {"status": "INCONCLUSIVE", "deletion_authorized": False}
    try:
        final = get("/version")
        if any(version.get(k) != final.get(k) for k in ("commit", "started_at")):
            rows.append(check("stable_process", "INCONCLUSIVE", "Core restarted or changed during audit"))
        else:
            rows.append(check("stable_process", "PASS", "Same component/process identity at both endpoints"))
    except (OSError, ValueError, error.URLError):
        rows.append(check("stable_process", "INCONCLUSIVE", "Final identity unavailable"))
    report["status"] = outcome(rows)
    return report


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--manifest", required=True, type=Path, help="Trusted deployed release manifest")
    p.add_argument("--expected-release", required=True)
    p.add_argument("--instrument", action="append", required=True)
    p.add_argument("--from-ms", required=True, type=int)
    p.add_argument("--to-ms", required=True, type=int)
    p.add_argument("--base-url", default="http://127.0.0.1:18080")
    p.add_argument("--storage-root", type=Path, help="Optional actual private filesystem for statvfs only")
    args = p.parse_args(argv)
    try:
        with args.manifest.open("rb") as file:
            raw = file.read(65537)
        if len(raw) > 65536:
            raise ValueError("oversized release manifest")
        manifest = json.loads(raw)
        if not isinstance(manifest, dict):
            raise ValueError("invalid release manifest")
        report = inspect(client(args.base_url, 5), manifest, args.expected_release,
                         args.instrument, args.from_ms, args.to_ms, int(time.time()*1000), args.storage_root)
        print(json.dumps(report, indent=2, sort_keys=True, allow_nan=False))
        return {"PASS": 0, "FAIL": 1, "INCONCLUSIVE": 2}[report["status"]]
    except (ValueError, OSError, error.URLError):
        print("Q10 local acceptance unavailable: check manifest, scope and local access", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
