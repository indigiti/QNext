"""Opt-in research readings, generated from finalized canonical bars.

Historical simulations are training/validation samples, NOT historical live
forecasts. Publish only a new observation actually made now, and keep its
availability timestamp immutable. No model promotion or trading actions.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import re
import tempfile
import time
from typing import Sequence

from .baseline import baseline_manifest, baseline_probabilities, classify_regime
from .calicells import ObservedOutcome, estimate_reading
from .client import MarketCoreHistoryClient, timeframe_to_milliseconds
from .domain import Bar, Prediction
from .features import build_feature_vector
from .outcomes import evaluate_outcome
from .prediction import predict

SCHEMA = "QNEXT.CALICELLS.RESEARCH/1"
LOOKBACK = 20
MAX_BARS = 1500
MAX_READINGS = 400
TIMEFRAMES = {"5s", "15s", "30s", "1m", "2m", "3m", "5m"}
QUALITY = {"GOOD", "RECOVERED"}


def _clock() -> int:
    return time.time_ns() // 1_000_000


def _eligible(window: Sequence[Bar], provider: str) -> bool:
    return bool(window) and bool(provider) and all(
        b.final and b.quality in QUALITY and b.authority_provider == provider
        and all(math.isfinite(v) and v > 0 for v in (b.open, b.high, b.low, b.close))
        and math.isfinite(b.volume)
        and (i == 0 or window[i - 1].close_time_ms == b.open_time_ms)
        for i, b in enumerate(window)
    )


def _prediction(window: Sequence[Bar], as_of: int, horizon: int) -> Prediction:
    f = build_feature_vector(window, as_of_time_ms=as_of, lookback=LOOKBACK,
                             configuration_hash=f"calicells-reference-v1:{horizon}",
                             calendar_version="canonical-contiguous-v1", session="contiguous")
    return predict(f, baseline_manifest(f.feature_set_version, as_of), baseline_probabilities,
                   horizon_bars=horizon, regime=classify_regime(f),
                   strategy_version="calicells-reference-v1")


def fit_live_reading(bars: Sequence[Bar], horizon: int, observed_ms: int,
                     clock=_clock) -> dict | None:
    if not 1 <= horizon <= 12:
        return None
    if not bars:
        return None
    # Keep gaps and degraded rows in the sequence so they cannot disappear from a window.
    ordered = sorted(bars, key=lambda b: b.open_time_ms)[-MAX_BARS:]
    if len(ordered) < LOOKBACK + horizon or any(
        ordered[i - 1].open_time_ms == ordered[i].open_time_ms for i in range(1, len(ordered))
    ):
        return None
    final = [b for b in ordered if b.final and b.close_time_ms <= observed_ms]
    if len(final) < LOOKBACK + horizon:
        return None
    origin = final[-1]
    step = timeframe_to_milliseconds(origin.timeframe)
    if observed_ms - origin.close_time_ms > step:
        return None
    if not _eligible(final[-LOOKBACK:], origin.authority_provider):
        return None
    # First derive the current direction from the last closed bar, without future prices.
    current = _prediction(final[-LOOKBACK:], origin.close_time_ms, horizon)
    if current.direction not in {"UP", "DOWN"}:
        return None
    samples: list[ObservedOutcome] = []
    # Disjoint outcome windows. Neither the current origin nor future bars
    # can contribute to the historical reference/validation samples.
    for i in range(LOOKBACK - 1, len(final) - horizon - 1, horizon):
        window = final[i - LOOKBACK + 1:i + horizon + 1]
        if not _eligible(window, origin.authority_provider):
            continue
        if any(b.instrument_id != origin.instrument_id or b.timeframe != origin.timeframe for b in window):
            continue
        p = _prediction(window[:LOOKBACK], final[i].close_time_ms, horizon)
        if (p.direction, p.regime) != (current.direction, current.regime):
            continue
        outcome = evaluate_outcome(p, origin_close=final[i].close,
                                   future_bars=window[LOOKBACK:])
        samples.append(ObservedOutcome(p, outcome, observed_ms))
    if len(samples) < 45:
        return None
    available_ms = clock()
    if available_ms <= observed_ms or available_ms - origin.close_time_ms > step:
        return None
    # The inference is made now; its features are restricted to the closed origin.
    current = _prediction(final[-LOOKBACK:], available_ms, horizon)
    train, holdout = samples[:-15], samples[-15:]
    estimate = estimate_reading(current, train, min_samples=30)
    if estimate is None:
        return None
    actuals = [int(s.outcome.return_value < 0 if current.direction == "UP"
                   else s.outcome.return_value > 0) for s in holdout]
    brier = math.fsum((estimate.reversal_probability - v) ** 2 for v in actuals) / len(actuals)
    return {
        "barTime": origin.open_time_ms, "availableAt": available_ms,
        "expectedReturnPct": estimate.expected_return_pct,
        "reversalProbability": estimate.reversal_probability,
        "direction": current.direction, "sampleCount": estimate.sample_count,
        "testSampleCount": len(holdout), "brier": brier, "calibrated": False,
        "originOpen": origin.open, "originHigh": origin.high,
        "originLow": origin.low, "originClose": origin.close,
        "horizonBars": horizon,
    }


def _key(instrument: str, timeframe: str) -> str:
    return hashlib.sha256(f"{instrument}|{timeframe}".encode()).hexdigest()


def _read(path: Path, max_bytes: int) -> dict:
    if path.is_symlink() or not path.is_file() or path.stat().st_size > max_bytes:
        return {}
    with path.open(encoding="utf-8") as h:
        value = json.load(h)
    return value if isinstance(value, dict) else {}


def _write(path: Path, value: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as h:
        tmp = Path(h.name)
        try:
            json.dump(value, h, allow_nan=False, separators=(",", ":"))
            h.flush()
            os.fsync(h.fileno())
            os.chmod(tmp, 0o640)
        except BaseException:
            tmp.unlink(missing_ok=True)
            raise
    try:
        os.replace(tmp, path)
    finally:
        tmp.unlink(missing_ok=True)


def run_once(config: Path, root: Path, url: str) -> None:
    settings = _read(config, 16384)
    if settings.get("schema") != SCHEMA or settings.get("publish_research") is not True:
        return
    targets = settings.get("targets")
    if not isinstance(targets, list) or not 1 <= len(targets) <= 4:
        return
    valid = []
    for t in targets:
        if not isinstance(t, dict):
            continue
        instrument, tf, horizon = t.get("instrument_id"), t.get("timeframe"), t.get("horizon_bars")
        if not isinstance(instrument, str) or not re.fullmatch(r"[A-Za-z0-9:_+.\-]{1,128}", instrument):
            continue
        if not isinstance(tf, str) or tf not in TIMEFRAMES or type(horizon) is not int or not 1 <= horizon <= 12:
            continue
        valid.append((instrument, tf, horizon))
    if not valid:
        return
    # One configured target per supervisor invocation. No new provider connection.
    instrument, tf, horizon = valid[(_clock() // 60000) % len(valid)]
    path = root / "calicells-public" / (_key(instrument, tf) + ".json")
    now = _clock()
    prior = _read(path, 262144)
    if prior.get("schema") == SCHEMA and prior.get("horizonBars") == horizon:
        if now - int(prior.get("checkedAt", 0)) < 30000:
            return
        readings = prior.get("readings", [])
        readings = readings[-MAX_READINGS:] if isinstance(readings, list) else []
    else:
        readings = []
    step = timeframe_to_milliseconds(tf)
    bars = MarketCoreHistoryClient(url, timeout=2).fetch_bars(
        instrument_id=instrument, timeframe=tf,
        from_ms=max(0, now - step * MAX_BARS), to_ms=now,
    )
    observed = _clock()
    reading = fit_live_reading(bars, horizon, observed)
    if reading is not None and not any(r.get("barTime") == reading["barTime"] for r in readings if isinstance(r, dict)):
        readings.append(reading)
    _write(path, {"schema": SCHEMA, "instrumentId": instrument, "timeframe": tf,
                  "horizonBars": horizon, "checkedAt": observed, "readings": readings[-MAX_READINGS:]})


def main() -> None:
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--config", required=True, type=Path)
    p.add_argument("--storage-root", required=True, type=Path)
    p.add_argument("--market-core-url", required=True)
    a = p.parse_args()
    run_once(a.config, a.storage_root, a.market_core_url)


if __name__ == "__main__":
    main()
