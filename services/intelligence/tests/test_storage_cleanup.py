import json
import os
from pathlib import Path
import tempfile
import unittest

from qnext_intelligence.storage_cleanup import preview, quarantine, restore, purge
from qnext_intelligence.lab_worker import process_request


class IntelligenceCleanupTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.private = Path(temporary.name)
        self.quant = self.private / "storage/intelligence"
        self.lab = self.private / "storage/intelligence-lab"
        self.quant.mkdir(parents=True)
        self.lab.mkdir()
        run = self.private / "run"
        run.mkdir()
        self.desired = run / "desired-state"
        self.desired.write_text("stopped")
        (self.quant / "models").mkdir()
        (self.quant / "models/production.json").write_text("protected")
        for name in ("features.jsonl", "predictions.jsonl", "outcomes.jsonl"):
            (self.quant / name).write_text(name)

    def lab_experiment(self, key, state):
        path = self.lab / "experiments" / key
        path.mkdir(parents=True)
        (path / "manifest.json").write_text(json.dumps({
            "schema": "QNEXT.INTELLIGENCE.LAB/1",
            "experiment_id": key, "lifecycle_state": state
        }))
        return path

    def test_quant_reset_restore_and_purge(self):
        plan = preview(self.quant, "quant")
        self.assertEqual(len(plan["targets"]), 3)
        report = quarantine(self.quant, "quant", "", plan["preview_token"], "RESET INTELLIGENCE DATA")
        self.assertEqual(report["reclaimed_bytes"], 0)
        self.assertEqual(preview(self.quant, "quant")["targets"], [])
        self.assertTrue((self.quant / "models/production.json").exists())
        restore(self.quant, "quant", report["batch_id"], "RESTORE INTELLIGENCE DATA")
        self.assertEqual((self.quant / "features.jsonl").read_text(), "features.jsonl")
        with self.assertRaises(ValueError):
            purge(self.quant, "quant", report["batch_id"], "PURGE BACKED UP INTELLIGENCE DATA")
        plan = preview(self.quant, "quant")
        report = quarantine(self.quant, "quant", "", plan["preview_token"], "RESET INTELLIGENCE DATA")
        with self.assertRaises(ValueError):
            purge(self.quant, "quant", report["batch_id"], "")
        result = purge(self.quant, "quant", report["batch_id"], "PURGE BACKED UP INTELLIGENCE DATA")
        self.assertGreater(result["removed_allocated_bytes"], 0)
        self.assertTrue((self.quant / "models/production.json").exists())

    def test_live_runtime_and_stale_preview_rejected(self):
        plan = preview(self.quant, "quant")
        self.desired.write_text("running")
        with self.assertRaises(ValueError):
            quarantine(self.quant, "quant", "", plan["preview_token"], "RESET INTELLIGENCE DATA")
        self.desired.write_text("stopped")
        (self.private / "run/market-core.pid").write_text(str(os.getpid()))
        with self.assertRaises(ValueError):
            quarantine(self.quant, "quant", "", plan["preview_token"], "RESET INTELLIGENCE DATA")
        (self.private / "run/market-core.pid").unlink()
        (self.quant / "features.jsonl").write_text("changed")
        with self.assertRaises(ValueError):
            quarantine(self.quant, "quant", "", plan["preview_token"], "RESET INTELLIGENCE DATA")
        self.assertTrue((self.quant / "features.jsonl").exists())

    def test_lab_protected_states_and_selected_experiment(self):
        for state in ("SHADOW", "CERTIFIED"):
            self.lab_experiment(state.lower(), state)
            with self.assertRaises(ValueError):
                preview(self.lab, "lab", state.lower())
        path = self.lab_experiment("draft", "EXPERIMENT")
        plan = preview(self.lab, "lab", "draft")
        report = quarantine(self.lab, "lab", "draft", plan["preview_token"], "RESET INTELLIGENCE DATA")
        self.assertFalse(path.exists())
        self.assertTrue((self.lab / "experiments/shadow").exists())
        restore(self.lab, "lab", report["batch_id"], "RESTORE INTELLIGENCE DATA")
        self.assertTrue(path.exists())
        with self.assertRaises(ValueError):
            preview(self.lab, "lab", "..")

    def test_isolated_card_removal_while_market_running(self):
        path = self.lab_experiment("draft", "EXPERIMENT")
        protected = self.lab_experiment("certified", "CERTIFIED")
        self.desired.write_text("running")
        (self.private / "run/market-core.pid").write_text(str(os.getpid()))
        plan = preview(self.lab, "lab", "draft")
        request = {"schema": "QNEXT.INTELLIGENCE.LAB.REQUEST/1", "request_id": "fixture",
                   "action": "remove-experiment", "payload": {"experimentId": "draft",
                   "previewToken": plan["preview_token"], "confirm": "REMOVE UNUSED LAB EXPERIMENT"}}
        args = {"storage_root": self.lab, "production_root": self.quant, "market_core_url": "http://unused"}
        with self.assertRaises(ValueError):
            process_request(request, **args)
        lock = self.private / "run/supervisor.lock"
        lock.mkdir()
        (lock / "pid").write_text(str(os.getpid()))
        with self.assertRaises(ValueError):
            process_request(request, supervisor_owned=True, **args)
        (lock / "pid").write_text(str(os.getppid()))
        # Generic cleanup is still offline-only, even with supervisor ownership.
        with self.assertRaises(ValueError):
            quarantine(self.lab, "lab", "draft", plan["preview_token"], "RESET INTELLIGENCE DATA")
        request["payload"]["experimentId"] = "certified"
        with self.assertRaises(ValueError):
            process_request(request, supervisor_owned=True, **args)
        request["payload"]["experimentId"] = "draft"
        result = process_request(request, supervisor_owned=True, **args)
        self.assertEqual(result["state"], "SUCCESS")
        self.assertFalse(path.exists())
        self.assertTrue(protected.exists())
        self.assertTrue((self.quant / "models/production.json").exists())
        self.assertEqual(self.desired.read_text(), "running")
        self.assertEqual(result["result"]["reclaimed_bytes"], 0)

    def test_links_rejected(self):
        (self.quant / "features.jsonl").unlink()
        (self.quant / "features.jsonl").symlink_to("/etc/passwd")
        with self.assertRaises(ValueError):
            preview(self.quant, "quant")


if __name__ == "__main__":
    unittest.main()
