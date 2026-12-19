# QNext engineering agent instructions

Follow docs/architecture/engineering-standards.md. Preserve Go Market Core
canonical market truth, SYN/SYN+ formulas and volume provenance, Vela primary
charting, PHP control-plane ownership and Python intelligence ownership.

Before changes, inspect affected source, contracts, tests and release gates.
When a trusted Graphify graph exists for the exact commit, use its local
architecture and impact reports to narrow investigation; verify findings against
source. Never treat inferred edges, missing edges or a stale graph as proof.
See docs/architecture/graphify-pilot.md. Do not install hooks or Graphify
automatically, send source to external models, or include graph artifacts
in commits, staging or production. Existing CI and staging certification
remain authoritative; no merge based solely on Graphify.

For work involving multiple AI contributors, follow
docs/operations/ai-contributor-protocol.md. Use one coordinator and task record,
assign non-overlapping file ownership, work from recorded commit SHAs, and
include a precise evidence and verification handoff. Do not claim live
certification from source review or CI alone.
