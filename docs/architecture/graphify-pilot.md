# QNext Graphify architecture pilot

Development tooling only. Do not install on staging or production, change Vela,
modify canonical SYN/SYN+ formulas, or add Graphify to runtime dependencies.

## GF1–GF2: inventory and opt-in extraction

Run from the repository root with Python 3.11.5–3.14. First inspect the exact
committed-source inventory (no third-party package required):

    python tools/graphify/graphify_pilot.py --output /tmp/qnext-graph-pilot

Review the selected files for embedded credentials or proprietary data.
The path filter is not a secret scanner. Do not proceed before a dependency and
license audit and review of the exact installed dependency set. In an isolated
development environment with network disabled for extraction, install the
reviewed candidate graphifyy==0.9.129 with reviewed locked transitive dependencies,
then run:

    python tools/graphify/graphify_pilot.py --output /tmp/qnext-graph-pilot --run

Only regular committed code blobs from eight reviewed application roots are
staged. No working-tree data, symlinks, fixtures, logs, configuration secrets,
generated build outputs, or research datasets are deliberately included.
The output must be a new directory outside the checkout; never commit it or
upload it to a public artifact. The subprocess gets a temporary home and
GRAPHIFY_BACKEND=none, two AST workers, and a 15-minute timeout.
This is not a network sandbox; enforce network isolation externally.
Run selection tests with:

    python -m unittest discover -s tools/graphify -p 'test_*.py'

## GF3–GF10: acceptance gates (not yet certified)

- Validate graph nodes/edges against sampled Go, PHP, Python and TypeScript
  source; trace SYN+, canonical candles, volume, storage and Vela refresh.
- Compare dependencies and coupling; treat inferred relationships as hypotheses,
  not proof. Review repeated code with language-native tools.
- Benchmark full and incremental builds; only adopt incremental indexing after
  correctness, stale/deleted file handling and cache isolation are verified.
- PR impact and architecture rules must be tested for false negatives and
  false positives; never replace existing functional tests or release gates.
- Codex should consult a verified graph at the exact commit, then read source;
  do not install global hooks automatically.
- CI initially runs only stdlib selection tests; no third-party install,
  graph publication, secrets, deployment or new mandatory checks.
- Verify the exact DigiOps artifact inventory and performance budget against
  baseline. The current release workflow stages explicit runtime files,
  not tools/graphify. A byte-size or runtime claim requires measurement.

GF1 is partial (upstream version/CLI reviewed; dependency security and license
review outstanding). GF2 code is a pilot. GF3–GF10 remain pending certification.
