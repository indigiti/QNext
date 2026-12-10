"""One-shot public staging sample. No credentials, mutations, or raw market payload logs."""
from datetime import datetime, timezone, timedelta
import json
from urllib.parse import urlencode
from staging_audit_probe import fetch, validate_json, validate_bars, classify_nifty

BASE = "https://stage.digiti.in/qnext/"
EXPECTED = "0bb443e3dd3211615e618bd2a980768b6aa910ce"

def get(path, shape):
    status, body, _ = fetch(BASE, path, 6)
    if status != 200:
        raise ValueError(f"HTTP {status}")
    return validate_json(body, shape)

def main():
    try:
        release = get("/qnext-release.json", {"commit": str})
        if release["commit"] != EXPECTED:
            print("INCONCLUSIVE: deployed commit differs from expected release")
            return 2
        settings = get("/api/v1/workspace-settings/", {"chartEngine": str})
        engine = settings["chartEngine"].lower()
        print("Vela configured:", engine == "vela")
        symbols = get("/api/v1/symbols/", {"symbols": list})
    except Exception as exc:
        print("INCONCLUSIVE: staging identity/catalog inaccessible:", type(exc).__name__)
        return 2
    targets = {}
    for item in symbols["symbols"]:
        if not isinstance(item, dict):
            continue
        category = classify_nifty(str(item.get("ticker", "")))
        ident = item.get("instrument_id")
        if category and isinstance(ident, str) and ident:
            targets.setdefault(category, ident)
    # Previous regular session's final hour, no off-hours freshness claims.
    ist = timezone(timedelta(hours=5, minutes=30))
    start = datetime(2026, 12, 10, 14, 30, tzinfo=ist)
    end = datetime(2026, 12, 10, 15, 30, tzinfo=ist)
    failures = int(engine != "vela")
    for label in ("NIFTY", "NIFTY SYN", "NIFTY SYN+"):
        for tf, step in (("5s", 5000), ("1m", 60000)):
            try:
                if label not in targets:
                    raise ValueError("missing symbol")
                query = urlencode({"instrument_id": targets[label], "timeframe": tf,
                                   "from_ms": int(start.timestamp()*1000),
                                   "to_ms": int(end.timestamp()*1000), "limit": 720 if tf == "5s" else 60})
                bars = get("/api/v1/bars/?" + query, {"bars": list})["bars"]
                validate_bars(bars, label)
                times = [bar["time"] for bar in bars]
                if any(t < int(start.timestamp()*1000) or t >= int(end.timestamp()*1000) or t % step for t in times):
                    raise ValueError("sample outside requested/aligned time window")
                if any(bar.get("final") is not True for bar in bars):
                    raise ValueError("historical sample contains non-final or missing final flag")
                gaps = sum(max(0, (b-a)//step-1) for a,b in zip(times,times[1:]))
                # Fixed, safe aggregate counts; no source payload values.
                print(json.dumps({"symbol": label, "timeframe": tf, "bars": len(bars),
                    "expected_full_grid": int((end-start).total_seconds()*1000/step),
                    "interior_missing_grid_slots": gaps,
                    "nonzero_volume_bars": sum((bar.get("volume") or 0) > 0 for bar in bars),
                    "observed_volume_status_bars": sum(bar.get("volume_status") == "OBSERVED" for bar in bars),
                    "futures_proxy_bars": sum(bar.get("volume_source") == "FUTURES_PROXY" for bar in bars),
                    "result": "SAMPLE_VALID"}, sort_keys=True))
            except Exception as exc:
                failures += 1
                print(label, tf, "FAIL", type(exc).__name__, str(exc)[:150])
    print("Historical sample is not live continuity, browser or host certification.")
    return 1 if failures else 0

if __name__ == "__main__":
    raise SystemExit(main())
