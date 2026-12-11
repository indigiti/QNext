import json
from pathlib import Path
import tempfile
import unittest

import qnext_storage_maintenance as maintenance


class LeanRecordingTests(unittest.TestCase):
    def test_policy_raw_capture_is_explicit_and_validated(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "config").mkdir()
            path = root / "config/storage-policy.json"
            self.assertEqual(maintenance.policy(root)["raw_capture"], "inherit")
            for value in ("inherit", "off", "on"):
                path.write_text(json.dumps({"raw_capture": value}))
                self.assertEqual(maintenance.policy(root)["raw_capture"], value)
            for value in (True, 0, "yes", None):
                path.write_text(json.dumps({"raw_capture": value}))
                with self.assertRaises(ValueError):
                    maintenance.policy(root)
