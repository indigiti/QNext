import unittest
from dataclasses import replace

from qnext_intelligence.calicells_live import fit_live_reading
from qnext_intelligence.domain import Bar


def bars(n=300):
    return [Bar("TEST", "1m", 60_000*i, 60_000*(i+1), 100+i, 101+i,
                100+i, 101+i, 1, authority_provider="test") for i in range(1, n+1)]


class LiveCaliTests(unittest.TestCase):
    def test_real_observation_timestamp_and_holdout(self):
        history = bars()
        now = history[-1].close_time_ms + 100
        result = fit_live_reading(history, 1, now, lambda: now+100)
        self.assertIsNotNone(result)
        self.assertEqual(result["barTime"], history[-1].open_time_ms)
        self.assertEqual(result["availableAt"], now+100)
        self.assertGreater(result["expectedReturnPct"], 0)
        self.assertEqual(result["reversalProbability"], 0)
        self.assertGreaterEqual(result["sampleCount"], 30)
        self.assertEqual(result["testSampleCount"], 15)
        self.assertFalse(result["calibrated"])

    def test_withhold_missing_quality_stale_or_insufficient(self):
        history = bars()
        now = history[-1].close_time_ms + 100
        self.assertIsNone(fit_live_reading(history[-30:], 1, now, lambda: now+100))
        self.assertIsNone(fit_live_reading(history[:-1] + [replace(history[-1], quality="DEGRADED")], 1, now, lambda: now+100))
        self.assertIsNone(fit_live_reading(history, 1, now+120_000, lambda: now+120_100))
        self.assertIsNone(fit_live_reading(history, 1, now, lambda: now))
