import subprocess
import tempfile
import unittest
from pathlib import Path
from graphify_pilot import select

class CorpusTest(unittest.TestCase):
    def test_committed_source_only(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            def git(*args):
                return subprocess.check_output(["git", "-C", str(repo), *args])
            git("init", "-q")
            included = ["apps/workspace/src/main.ts", "apps/shared/theme.ts", "services/market-core/internal/core.go",
                        "services/ops-api/src/Controller.php", "services/intelligence/qnext_intelligence/engine.py"]
            excluded = ["storage/ticks.py", "fixtures/market/example.py", "config/secret.py",
                        "apps/workspace/src/node_modules/a.js", "apps/workspace/src/secret.ts",
                        "apps/workspace/src/.env", "apps/workspace/src/ticks.jsonl",
                        "services/market-core/internal/testdata/raw.go"]
            for name in included + excluded:
                path = repo / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("source")
            git("add", ".")
            git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
            (repo / "apps/workspace/src/untracked.ts").write_text("untracked")
            commit = git("rev-parse", "HEAD").decode().strip()
            self.assertEqual({str(x[0]) for x in select(repo, commit)}, set(included))

if __name__ == "__main__":
    unittest.main()
