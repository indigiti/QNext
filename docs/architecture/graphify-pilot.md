# QNext Graphify architecture intelligence

Development-only, opt-in local extraction. No Graphify runtime dependencies,
production service, deployment changes, external LLM or automatic Codex hooks.
Go remains canonical market truth; Vela remains primary charting. Existing
functional, performance and release gates are authoritative.

## GF1: compatibility/security

Candidate: graphifyy==0.9.129, upstream Apache-2.0 (review bundled notices and
transitive licenses). Python 3.12 CI. CI installs exact version pins from tools/graphify/requirements-ci.txt
(wheel-only), runs pip check and pip-audit, records exact resolved versions and
prints license metadata. The first run caught an outdated pip 25.0.1; the
candidate now pins pip 26.3.1 without suppressing advisories. These are evidence, not a completed human supply-chain review.
Lock transitive dependency hashes and review licenses before broad adoption.
No package execution on fork PRs. No credentials or graph artifacts are uploaded.
The Graphify run occurs with network namespace isolation and a non-root user.

## GF2–GF5: source inventory, local graph, analysis and incremental reuse

    python tools/graphify/graphify_pilot.py --output /tmp/qnext-graph

Review the allowlist and source for embedded sensitive content. It includes eight
source roots and six explicit language/module manifests, excludes working-tree
data, symlinks, fixtures, logs and generated outputs by path and extension.
A filter is not a secret scanner. Do not run on private data without review.
Use an isolated virtualenv and reviewed package/dependency lock; disable network
externally during extraction. Run:

    python tools/graphify/graphify_pilot.py --output /tmp/qnext-graph --run
    python tools/graphify/graphify_analysis.py --graph /tmp/qnext-graph

Results: upstream graph.json and reports; QNext offline HTML and JSON show
module edges, coverage, import cycle components, coupling hotspots and identical
file candidates. Coupling is not cyclomatic complexity, and identical files are
not semantic duplicates. Use language-native tools for detailed complexity and
duplicate-block audits. The source audit additionally computes 12-line normalized
cross-file duplicate windows and tree-sitter branch-node proxy scores for Go,
PHP, Python and JavaScript/TypeScript (not formal cyclomatic complexity).
Run with the reviewed Graphify environment:

    python tools/graphify/source_audit.py --output /tmp/qnext-source-audit.json

Missing edges and inferred edges are not proof.
The report validates the graph digest and exact committed blob inventory.

    python tools/graphify/graphify_pilot.py --output /tmp/qnext-new --reuse-cache /tmp/qnext-graph --run
    python tools/graphify/graphify_analysis.py --graph /tmp/qnext-new --baseline /tmp/qnext-graph

Reuse only trusted local AST cache files, never semantic caches or old graph
outputs. New extraction restages the exact commit; deleted files are not staged.
CI compares warm and cold resolved file graphs and tests changed/deleted/new
files in a synthetic repository. No claim of speedup without measured results.

## GF6–GF8: PR impact and ownership review

Baseline and head graph reports compute changed paths and reverse dependency
closure from the union of baseline and new edges, including deleted files.
Protected runtime paths are flagged for review. New direct cross-ownership code
dependencies are advisory findings; API contracts are not forbidden dependencies.
No automated blocking based on uncertain inference. Read actual source and tests.
AGENTS.md directs Codex to use only commit-bound graphs and preserves existing
engineering standards. No hooks are installed.

## GF9–GF10: CI and deployment certification

CI runs stdlib tests and verifies pilot change-path isolation, then audits
dependencies and runs offline real-repository extraction, coverage (85% source
file threshold), warm/cold comparison, synthetic incremental tests and graph
output size (256 MiB) and timing measurement. Reports remain in runner temp;
no public graph publication. To inspect local output, see commands above.
Routine source PRs run a cheap standard-library inventory and protected-path
scope review. Full dependency graph comparison and source audit are opt-in on
same-repo PRs with the graphify-certify label, automatic for the pilot branch,
or manually dispatched. Fork PRs never run third-party package extraction.
The existing DigiOps workflow uses explicit runtime assembly, not tools/graphify.
Exact built release artifact comparison remains required for claims of unchanged
payload size. Do not deploy this development tooling.

Status: implementation candidates; certification requires actual green CI,
reviewed dependency lock/license audit, graph/source accuracy sampling and
release isolation evidence. No claim of full certification from code alone.

The pinned Graphify export restores directional source/target endpoints even
when its storage graph has directed=false. Certification rejects zero resolved
cross-file dependencies and tests known dependency directions after edits.

## Pre-merge license and package review

The five missing license metadata fields were checked against exact-version upstream license files (MIT: markdown-it-py 4.3.0, mdurl 0.1.2, tomli-w 1.2.0, tree-sitter Python bindings 0.25.2; Apache-2.0: pip-audit 2.10.1):

- https://github.com/executablebooks/markdown-it-py/blob/v4.3.0/LICENSE
- https://github.com/executablebooks/mdurl/blob/0.1.2/LICENSE
- https://github.com/hukkin/tomli-w/blob/1.2.0/LICENSE
- https://github.com/tree-sitter/py-tree-sitter/blob/v0.25.2/LICENSE
- https://github.com/pypa/pip-audit/blob/v2.10.1/LICENSE

This is an upstream source license check, not formal legal approval or review of every bundled wheel notice. Existing CI license metadata and notices must be retained. The pilot CI now emits wheel hashes for a reviewed hash-pinned follow-up; generated hashes alone are not yet a committed enforcement lock. It checks five known TypeScript imports in the actual QNext graph and invokes the existing release workflow for an immutable pre-merge candidate. Compare its runtime component inventory to the base release; no graph is published or deployed.

## Hash enforcement follow-up

The CI requirements file now contains 60 exact versions and matching wheel SHA-256 hashes from the two successful December 10 runs. The bootstrap pip and complete environment both use --require-hashes and wheel-only installation. The lock is scoped to CPython 3.12 Linux x86_64; platform or version changes require reviewed regeneration. See graphify-ga-audit.md for the read-only audit baseline. This does not replace human review of bundled notices or establish live performance.
