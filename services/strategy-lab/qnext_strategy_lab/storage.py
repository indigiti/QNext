from __future__ import annotations

import json
import os
import tempfile
from pathlib import Path

from .engine import BacktestResult


class ImmutableRunStore:
    """File-backed immutable storage for Q4 run artifacts."""

    def __init__(self, root: str | Path) -> None:
        self.root = Path(root)

    def write(self, result: BacktestResult) -> Path:
        self.root.mkdir(parents=True, exist_ok=True)
        destination = self.root / f"{result.run_id}.json"
        content = json.dumps(result.summary(), sort_keys=True, indent=2) + "\n"
        fd, name = tempfile.mkstemp(prefix=".run-", dir=self.root)
        temp = Path(name)
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as output:
                output.write(content)
                output.flush()
                os.fsync(output.fileno())
            try:
                os.link(temp, destination)  # atomic, never replace a published run
            except FileExistsError:
                if destination.read_text(encoding="utf-8") != content:
                    raise RuntimeError("immutable run id collision")
            if os.name == "posix":
                directory = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY)
                try:
                    os.fsync(directory)
                finally:
                    os.close(directory)
            return destination
        finally:
            temp.unlink(missing_ok=True)
