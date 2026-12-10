"""Read-only, commit-bound GA1–GA10 triage. No deletion or runtime edits."""
import argparse
from collections import Counter
import json
from pathlib import Path
from graphify_analysis import load, facts, module

def summarize(manifest, graph, analysis, source, limit=10):
    if analysis["commit"] != manifest["commit"] or source["commit"] != manifest["commit"]:
        raise ValueError("audit inputs must describe the same commit")
    covered, edges = facts(manifest, graph)
    if not edges or analysis["resolved_file_edges"] != len(edges):
        raise ValueError("missing or inconsistent dependency analysis")
    incoming = {b for _, b, _, _ in edges}
    # No incoming resolved file edge is NOT evidence of unreachable code.
    # Exclude obvious tests and known entrypoints from the candidate list.
    candidates = sorted(p for p in covered-incoming if Path(p).suffix.lower() in {".go",".py",".php",".ts",".tsx",".js",".jsx",".mjs",".cjs"} and
                        not Path(p).name.startswith(("test_", "main.", "index.", "__init__.")) and
                        not Path(p).name.endswith(("_test.go",".test.ts",".spec.ts")) and
                        not any(x in Path(p).parts for x in ("cmd","public","tests","test")))
    groups = Counter(module(p) for p in candidates)
    return {
        "schema":"QNEXT.GA.BASELINE/1", "commit":manifest["commit"],
        "covered_files":len(covered), "resolved_file_edges":len(edges),
        "functions":source["functions"], "parse_error_files":source["parse_error_files"],
        "GA1_no_resolved_incoming_candidates":{"count":len(candidates),"modules":dict(sorted(groups.items())),"sample":candidates[:limit]},
        "GA2_duplicate_candidates":{"exact_file_groups":len(analysis["identical_file_candidates"]),"window_groups_returned":len(source["duplicate_window_candidates"]),"sample":source["duplicate_window_candidates"][:limit]},
        "GA3_import_cycle_candidates":{"count":len(analysis["import_cycle_components"]),"sample":analysis["import_cycle_components"][:limit]},
        "GA4_to_GA8_coupling_hotspots":analysis["coupling_hotspots"][:limit],
        "GA4_to_GA8_branch_proxy_hotspots":source["branch_proxy_hotspots"][:limit],
        "GA9_boundary_findings":{"count":len(analysis["all_boundary_findings"]),"sample":analysis["all_boundary_findings"][:limit]},
        "GA10_live_certification":"not performed",
        "advisory":True,
    }

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--graph",type=Path,required=True)
    p.add_argument("--source-audit",type=Path,required=True)
    a=p.parse_args()
    m,g=load(a.graph)
    analysis=json.loads((a.graph/"qnext-analysis.json").read_text())
    source=json.loads(a.source_audit.read_text())
    report=summarize(m,g,analysis,source)
    # Bounded report: source paths, counts, line ranges and hashes only.
    # Graph and source contents never uploaded.
    print("BEGIN_QNEXT_GA_BASELINE")
    print(json.dumps(report,indent=2))
    print("END_QNEXT_GA_BASELINE")

if __name__=="__main__":
    main()
