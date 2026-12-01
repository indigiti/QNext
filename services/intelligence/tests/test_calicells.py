from dataclasses import replace
import unittest

from qnext_intelligence.calicells import ObservedOutcome, estimate_reading
from qnext_intelligence.domain import Prediction, Outcome


def prediction(i):
    return Prediction(
        prediction_id=str(i), instrument_id="TEST", timeframe="1m",
        prediction_time_ms=i * 1000, feature_set_version="1",
        feature_snapshot_hash="features", model_name="test", model_version="1",
        model_hash="model", regime="TREND", direction="UP",
        probabilities={"UP": 1.0}, horizon_bars=1, data_quality="GOOD",
        state="IMMUTABLE", authority_provider="test", calendar_version="1",
        session="regular", strategy_version="1", configuration_hash="config",
        decision_context_hash=str(i),
    )


def observed(i):
    p = prediction(i)
    outcome = Outcome(p.prediction_id, -0.01 if i % 2 else 0.03, 0, 0, "UP", True, i * 1000 + 500)
    return ObservedOutcome(p, outcome, i * 1000 + 600)


class CaliCellsTests(unittest.TestCase):
    def test_causal_empirical_reading(self):
        history = [observed(i) for i in range(1, 31)]
        result = estimate_reading(prediction(31), history)
        self.assertIsNotNone(result)
        self.assertAlmostEqual(result.expected_return_pct, 1.0)
        self.assertEqual(result.reversal_probability, 0.5)
        self.assertFalse(result.calibrated)
        self.assertEqual(result.sample_count, 30)

    def test_no_leakage_or_duplicate_samples(self):
        history = [observed(i) for i in range(1, 30)]
        late = replace(observed(30), available_at_ms=31000)
        self.assertIsNone(estimate_reading(prediction(31), history + [late, history[0]]))
        other = replace(observed(30), prediction=replace(prediction(30), model_hash="other"))
        self.assertIsNone(estimate_reading(prediction(31), history + [other]))
