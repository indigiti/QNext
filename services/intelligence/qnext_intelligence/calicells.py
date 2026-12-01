"""Research-only causal empirical reading; not a calibrated production model."""
from __future__ import annotations

from dataclasses import dataclass
import math
from typing import Sequence

from .domain import Prediction, Outcome


@dataclass(frozen=True, slots=True)
class ObservedOutcome:
    prediction: Prediction
    outcome: Outcome
    available_at_ms: int


@dataclass(frozen=True, slots=True)
class EmpiricalReading:
    expected_return_pct: float
    reversal_probability: float
    sample_count: int
    as_of_ms: int
    calibrated: bool = False


def estimate_reading(
    current: Prediction, history: Sequence[ObservedOutcome], *, min_samples: int = 30
) -> EmpiricalReading | None:
    """Condition on model, instrument, timeframe, horizon and directional regime.

    Reversal means a terminal return opposite to the predicted direction;
    flat outcomes count as non-reversals. Use only non-overlapping resolved
    windows available strictly before current prediction. This empirical
    research baseline must not be represented as calibrated probability.
    """
    if min_samples < 30 or current.state != "IMMUTABLE" or current.direction not in {"UP", "DOWN"}:
        return None
    if current.data_quality not in {"GOOD", "RECOVERED"}:
        return None
    accepted: list[float] = []
    seen: set[str] = set()
    end = -1
    for sample in sorted(history, key=lambda s: (s.prediction.prediction_time_ms, s.prediction.prediction_id)):
        p, o = sample.prediction, sample.outcome
        if (
            p.state != "IMMUTABLE"
            or p.data_quality not in {"GOOD", "RECOVERED"}
            or (p.instrument_id, p.timeframe, p.horizon_bars, p.model_hash, p.direction, p.regime, p.configuration_hash, p.calendar_version, p.session)
            != (current.instrument_id, current.timeframe, current.horizon_bars, current.model_hash, current.direction, current.regime, current.configuration_hash, current.calendar_version, current.session)
            or o.prediction_id != p.prediction_id
            or p.prediction_id in seen
            or p.prediction_time_ms < end
            or not p.prediction_time_ms < o.evaluated_at_ms <= sample.available_at_ms < current.prediction_time_ms
            or not math.isfinite(o.return_value)
        ):
            continue
        accepted.append(o.return_value)
        seen.add(p.prediction_id)
        end = o.evaluated_at_ms
    if len(accepted) < min_samples:
        return None
    reverse = sum((r < 0 if current.direction == "UP" else r > 0) for r in accepted)
    expected = math.fsum(accepted) / len(accepted) * 100
    if not math.isfinite(expected):
        return None
    return EmpiricalReading(expected, reverse / len(accepted), len(accepted), current.prediction_time_ms)
