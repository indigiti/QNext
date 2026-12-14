#!/usr/bin/env python3
"""Read-only host-local chart API evidence; not disk or exchange truth.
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
def require_loopback(url):
    parsed = parse.urlsplit(url)
    if (parsed.scheme != "http" or parsed.hostname not in ("localhost", "127.0.0.1", "::1")
            or parsed.username or parsed.password or parsed.query or parsed.fragment or parsed.path not in ("", "/")):
        raise ValueError("Use a loopback HTTP origin")
    return url.rstrip("/")
FRAMES = {"5s": 5000, "1m": 60000}
DERIVED_FRAMES = {**{f"{n}s": ("5s", n*1000) for n in (10, 15, 30, 45)},
                  **{f"{n}m": ("1m", n*60000) for n in (2, 3, 5, 10, 15, 30)}}
MAX_SYMBOLS = 8
MAX_RESPONSE = 4 * 1024 * 1024
GOOD_QUALITY = {"GOOD", "RECOVERED"}
class NoRedirect(request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None
def client(base, timeout):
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
    return check("identity", "PASS", "Core matches release manifest",
                 release_commit=expected_release, core_commit=expected)
def validate_window(start, end, now):
    if (not integer(start) or not integer(end) or start % 60000 or end % 60000
            or not 120000 <= end - start <= 1800000 or end > now - 30000
            or now - start > 31 * 86400000):
        raise ValueError("Use a closed minute-aligned 2..30m window within 31 days, ending 30s ago")
def calendar_window(payload, start, end):
    windows = payload.get("windows")
    if (payload.get("session") != "regular" or not payload.get("version")
            or not isinstance(windows, list)):
        return None
    matches = [w for w in windows if isinstance(w, list) and len(w) == 2
               and all(integer(v) for v in w) and w[0] <= start < end <= w[1]]
    return matches[0] if len(matches) == 1 else None
def calendar_allows(payload, start, end):
    return calendar_window(payload, start, end) is not None
def complete_bucket_window(start, end, anchor, step):
    # Exchange-relative alignment, not UTC wall-clock rounding. Only audit
    # complete buckets wholly contained in the certified regular window.
    first = anchor + ((start-anchor+step-1)//step)*step
    last = anchor + ((end-anchor)//step)*step
    return (first, last) if last > first else None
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
                 "REST futures-proxy values only; overlays may conceal disk differences",
                 compared=compared, unavailable=unavailable, mismatches=mismatches)
def rollup_parity(source, target, step, width):
    compared = mismatches = unavailable = 0
    for at, bar in target.items():
        children = [source.get(t) for t in range(at, at+width, step)]
        group = children + [bar]
        if any(not x or x.get("quality") not in GOOD_QUALITY for x in group):
            unavailable += 1
            continue
        expected = [children[0]["open"], max(x["high"] for x in children),
                    min(x["low"] for x in children), children[-1]["close"]]
        mismatch = any(not math.isclose(v, bar[k], rel_tol=0, abs_tol=1e-8)
                       for k,v in zip(("open","high","low","close"),expected))
        volume_ok = all(x.get("volume_status") == "OBSERVED" and x.get("volume_source")
                        and x.get("volume_source") == bar.get("volume_source") for x in group)
        if volume_ok:
            mismatch |= not math.isclose(sum(x["volume"] for x in children), bar["volume"],
                                         rel_tol=0, abs_tol=1e-5)
        else:
            unavailable += 1
        mismatches += mismatch
        compared += 1
    return check("rollup_parity", "FAIL" if mismatches else "INCONCLUSIVE" if unavailable or not compared else "PASS",
                 "Chart API rollup comparison; not a disk or deletion certificate",
                 compared=compared, unavailable=unavailable, mismatches=mismatches)
def recovery_evidence(feed):
    recovery = feed.get("gap_recovery")
    if not isinstance(recovery, dict) or not all(integer(recovery.get(k)) for k in ("attempts", "successes", "failures")):
        return check("recovery", "INCONCLUSIVE", "Recovery counters unavailable")
    attempts, successes, failures = (recovery[k] for k in ("attempts", "successes", "failures"))
    if attempts != successes + failures:
        return check("recovery", "INCONCLUSIVE", "Inconsistent recovery counters")
    return check("recovery", "INCONCLUSIVE",
                 "Recovery counters only; no drill or repair authorization",
                 attempts=attempts, successes=successes, failures=failures,
                 exact_tick_replay=recovery.get("exact_tick_replay") is True,
                 automatic_repair_authorized=False)
def inspect(get, manifest, expected_release, instruments, start, end, now, storage_root=None, one_second=(), derived=()):
    validate_window(start, end, now)
    if (not 1 <= len(instruments) <= MAX_SYMBOLS or len(set(instruments)) != len(instruments)
            or any(not isinstance(i, str) or not i or len(i) > 128 for i in instruments)):
        raise ValueError("Supply 1..8 distinct canonical instrument IDs")
    if len(set(derived)) != len(derived) or any(tf not in DERIVED_FRAMES for tf in derived):
        raise ValueError("Unsupported or duplicate derived interval")
    if not set(one_second).issubset(instruments):
        raise ValueError("1s instruments must be in audit scope")
    rows = []
    report = {"schema": "QNEXT.LOCAL.ACCEPTANCE/1", "scope": "declared instrument/window chart API evidence",
              "window": {"from_ms": start, "to_ms": end}, "instrument_ids": instruments,
              "generated_at_ms": now, "checks": rows, "full_live_certification": False,
              "derived_timeframes": list(derived)}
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
    ids = {row.get("instrument_id") for row in catalog if isinstance(row, dict)}
    samples = {}
    for instrument in instruments:
        if instrument not in ids:
            rows.append(check("catalog", "FAIL", "Requested instrument absent", instrument_id=instrument))
            continue
        query = {"instrument_id": instrument, "from_ms": start, "to_ms": end}
        try:
            window = calendar_window(get("/api/v1/calendar", query), start, end)
            if window is None:
                rows.append(check("calendar", "INCONCLUSIVE", "Not within one certified session", instrument_id=instrument))
                continue
        except (OSError, ValueError, error.URLError):
            rows.append(check("calendar", "INCONCLUSIVE", "Calendar inaccessible", instrument_id=instrument))
            continue
        frames = ({"1s": 1000, **FRAMES} if instrument in one_second else FRAMES)
        for tf, step in frames.items():
            began = time.monotonic()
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
                              "Final API slots; not disk integrity",
                              instrument_id=instrument, timeframe=tf, observed=len(seen), missing=missing, degraded=degraded,
                              elapsed_ms=round((time.monotonic()-began)*1000, 2)))
            samples[instrument, tf] = seen
        for a, b in ([("1s","5s"), ("5s","1m")] if instrument in one_second else [("5s","1m")]):
            rows.append(dict(rollup_parity(samples.get((instrument,a), {}), samples.get((instrument,b), {}), FRAMES.get(a,1000), FRAMES[b]),
                             instrument_id=instrument, source=a, target=b))
        for tf in derived:
            source_tf, width = DERIVED_FRAMES[tf]
            bounds = complete_bucket_window(start, end, window[0], width)
            fields = {"instrument_id": instrument, "timeframe": tf}
            if bounds is None:
                rows.append(check("derived_coverage", "INCONCLUSIVE",
                                  "No whole session-aligned bucket in audit window", **fields))
                continue
            first, last = bounds
            began = time.monotonic()
            try:
                payload = get("/api/v1/bars", dict(query, timeframe=tf, from_ms=first,
                              to_ms=last, limit=(last-first)//width))
            except (OSError, ValueError, error.URLError):
                rows.append(check("derived_coverage", "INCONCLUSIVE", "Derived endpoint unavailable", **fields))
                continue
            try:
                seen, missing, degraded = candle_sample(payload, first, last, width)
            except ValueError as exc:
                rows.append(check("derived_coverage", "FAIL", str(exc), **fields))
                continue
            rows.append(check("derived_coverage", "FAIL" if missing else "INCONCLUSIVE" if degraded else "PASS",
                              "Complete session-aligned derived API slots; not disk integrity",
                              observed=len(seen), missing=missing, degraded=degraded,
                              elapsed_ms=round((time.monotonic()-began)*1000, 2), **fields))
            rows.append(dict(rollup_parity(samples.get((instrument,source_tf), {}), seen,
                                           FRAMES[source_tf], width),
                             instrument_id=instrument, source=source_tf, target=tf))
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
    p.add_argument("--one-second", action="append", default=[], help="Also audit 1s for this instrument")
    p.add_argument("--derived", action="append", choices=tuple(DERIVED_FRAMES), default=[],
                   help="Audit a derived intraday interval against canonical source; repeat as needed")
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
                         args.instrument, args.from_ms, args.to_ms, int(time.time()*1000), args.storage_root, args.one_second, args.derived)
        print(json.dumps(report, indent=2, sort_keys=True, allow_nan=False))
        return {"PASS": 0, "FAIL": 1, "INCONCLUSIVE": 2}[report["status"]]
    except (ValueError, OSError, error.URLError):
        print("Q10 local acceptance unavailable: check manifest, scope and local access", file=sys.stderr)
        return 2
if __name__ == "__main__":
    raise SystemExit(main())
