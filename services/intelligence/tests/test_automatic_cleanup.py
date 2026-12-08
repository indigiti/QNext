import datetime as dt
import json
from pathlib import Path
import tempfile
import unittest

from qnext_intelligence import automatic_cleanup


class AutomaticCleanupTests(unittest.TestCase):
    def test_dormant_generation_and_retired_lab_only(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "run").mkdir()
            (root / "run/desired-state").write_text("stopped")
            quant = root / "storage/intelligence"
            quant.mkdir(parents=True)
            for name in ("features.jsonl", "predictions.jsonl", "outcomes.jsonl"):
                (quant / name).write_text("fixture\n")
            models = quant / "models"
            models.mkdir()
            (models / "production.json").write_text("protected")
            labs = root / "storage/intelligence-lab/experiments"
            for key, state in (("retired", "RETIRED"), ("shadow", "SHADOW"), ("certified", "CERTIFIED")):
                exp = labs / key
                exp.mkdir(parents=True)
                (exp / "manifest.json").write_text(json.dumps({
                    "schema": "QNEXT.INTELLIGENCE.LAB/1",
                    "experiment_id": key, "lifecycle_state": state,
                }))
            now = dt.datetime.now(dt.timezone.utc) + dt.timedelta(days=100)
            policy = {"lab_quarantine_days": 90, "quant_quarantine_days": 90}
            report = automatic_cleanup.sweep(root, policy, now)
            self.assertEqual(report["quant"]["state"], "QUARANTINED")
            self.assertEqual(report["lab"]["state"], "QUARANTINED")
            self.assertTrue((models / "production.json").exists())
            self.assertTrue((labs / "shadow").exists())
            self.assertTrue((labs / "certified").exists())
            self.assertFalse((labs / "retired").exists())
            self.assertEqual(report["reclaimed_bytes"], 0)

    def test_active_runtime_refused(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "storage").mkdir()
            (root / "run").mkdir()
            (root / "run/desired-state").write_text("running")
            with self.assertRaises(ValueError):
                automatic_cleanup.sweep(root, {"quant_quarantine_days": 30}, dt.datetime.now(dt.timezone.utc))


if __name__ == "__main__":
    unittest.main()
