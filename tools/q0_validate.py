#!/usr/bin/env python3
import json
import statistics
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

required = [
    "schemas/protobuf/qnext/market/v1/market.proto",
    "schemas/protobuf/qnext/instrument/v1/instrument.proto",
    "schemas/protobuf/qnext/synthetic/v1/synthetic.proto",
    "schemas/protobuf/qnext/intelligence/v1/intelligence.proto",
    "schemas/protobuf/qnext/strategy/v1/strategy.proto",
    "schemas/openapi/qnext.yaml",
    "schemas/asyncapi/qnext-stream.yaml",
]
for relative in required:
    if not (ROOT / relative).is_file():
        raise SystemExit(f"missing required contract: {relative}")

ticks = []
with (ROOT / "fixtures/market/nifty_ticks.jsonl").open() as fh:
    for line in fh:
        if line.strip():
            ticks.append(json.loads(line))

if not ticks:
    raise SystemExit("NIFTY fixture is empty")

times = [x["event_time_ms"] for x in ticks]
seqs = [x["sequence"] for x in ticks]
if times != sorted(times):
    raise SystemExit("NIFTY fixture event times are not ordered")
if len(set(seqs)) != len(seqs):
    raise SystemExit("NIFTY fixture contains duplicate sequences")
if any(x["instrument_id"] != "NSE:NIFTY50" for x in ticks):
    raise SystemExit("NIFTY fixture contains unexpected instrument")

syn = json.loads((ROOT / "fixtures/synthetic/nifty_syn.json").read_text())
values = []
for c in syn["candidates"]:
    actual = c["strike"] + c["call"] - c["put"]
    if actual != c["expected"]:
        raise SystemExit(f"synthetic candidate mismatch at strike {c['strike']}")
    if c["accepted"]:
        values.append(actual)

if len(values) < syn["minimum_valid_candidates"]:
    raise SystemExit("not enough valid synthetic candidates")

actual_syn = statistics.median(values)
if actual_syn != syn["expected_synthetic"]:
    raise SystemExit(f"synthetic median mismatch: {actual_syn}")

# The supported runtime defaults must not silently drift back to the
# old 8080 listener. Explicit operator overrides are unaffected.
for relative in (
    "deploy/qnext-ops-helper",
    "deploy/qnext-runtime.env.example",
    "deploy/qnext-ops.env.example",
    "services/ops-api/src/OpsConfig.php",
    "apps/workspace/vite.config.ts",
):
    source = (ROOT / relative).read_text()
    if "127.0.0.1:8080" in source or "127.0.0.1:18080" not in source:
        raise SystemExit(f"legacy or missing Market Core port default: {relative}")

print("Q0 fixture/contract validation: PASS")
