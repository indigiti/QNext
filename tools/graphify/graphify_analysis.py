"""Commit-bound advisory Graphify analysis. No external dependencies."""
import argparse
from collections import Counter, defaultdict, deque
import hashlib
import json
from pathlib import Path, PurePosixPath
import html
from graphify_pilot import git, select, VERSION, CONTEXT

DEPENDENCIES = {"imports", "imports_from", "calls", "indirect_call", "inherits", "uses", "references"}
PROTECTED = ("services/market-core/", "apps/workspace/", "apps/shared/", "services/ops-api/",
             "services/intelligence/", "services/strategy-lab/", "config/", "schemas/", "deploy/")

def module(path):
    return "/".join(PurePosixPath(path).parts[:2])

def load(folder):
    m = json.loads((folder / "pilot-manifest.json").read_text())
    raw = (folder / "graphify-out" / "graph.json").read_bytes()
    if m.get("graphify_version") != VERSION or m.get("graph_sha256") != hashlib.sha256(raw).hexdigest():
        raise ValueError("graph identity mismatch")
    g = json.loads(raw)
    if not isinstance(g.get("nodes"), list) or not isinstance(g.get("links", g.get("edges")), list):
        raise ValueError("unsupported graph schema")
    return m, g

def facts(manifest, graph):
    files = set(manifest["files"])
    nodes = {}
    for n in graph["nodes"]:
        if n.get("source_file") in files:
            nodes[n["id"]] = n["source_file"]
    if not nodes:
        raise ValueError("no nodes tied to reviewed source inventory")
    edges = set()
    for e in graph.get("links", graph.get("edges", [])):
        if e.get("relation") not in DEPENDENCIES:
            continue
        # Graphify 0.9.129 export.to_json restores original source/target
        # direction and removes _src/_tgt even when directed=false.
        # load() checks the pinned exporter version and graph digest.
        if ("_src" in e) != ("_tgt" in e):
            raise ValueError("incomplete directional edge metadata")
        a = nodes.get(e.get("_src", e.get("source")))
        b = nodes.get(e.get("_tgt", e.get("target")))
        if a and b and a != b:
            edges.add((a, b, e["relation"], str(e.get("confidence", "UNKNOWN"))))
    return set(nodes.values()), edges

def impact(changed, edges):
    reverse = defaultdict(set)
    for a, b, _, _ in edges:
        reverse[b].add(a)
    seen = set(changed)
    queue = deque(sorted(seen))
    while queue:
        for parent in sorted(reverse[queue.popleft()] - seen):
            seen.add(parent)
            queue.append(parent)
    return sorted(seen - set(changed))

def forbidden(edges):
    # Advisory: extracted code references across ownership layers; HTTP/schema
    # contracts do not constitute a forbidden implementation dependency.
    return sorted((a,b,r,c) for a,b,r,c in edges if
        (a.startswith("services/market-core/") and b.startswith(("apps/", "services/ops-api/", "services/intelligence/", "services/strategy-lab/"))) or
        (a.startswith("apps/") and b.startswith("services/")))

def import_cycles(edges):
    # Iterative Kosaraju SCC; no recursion limit on large repositories.
    forward, reverse = defaultdict(set), defaultdict(set)
    for a,b,r,_ in edges:
        if r in {"imports", "imports_from"}:
            forward[a].add(b)
            reverse[b].add(a)
    vertices = set(forward) | set(reverse)
    done, order = set(), []
    for root in sorted(vertices):
        if root in done:
            continue
        stack = [(root,False)]
        while stack:
            v, finish = stack.pop()
            if finish:
                order.append(v)
            elif v not in done:
                done.add(v)
                stack.append((v,True))
                stack.extend((w,False) for w in sorted(forward[v], reverse=True) if w not in done)
    done, cycles = set(), []
    for root in reversed(order):
        if root in done:
            continue
        component, stack = [], [root]
        done.add(root)
        while stack:
            v = stack.pop()
            component.append(v)
            for w in reverse[v] - done:
                done.add(w)
                stack.append(w)
        if len(component)>1:
            cycles.append(sorted(component))
    return sorted(cycles)

def report(manifest, graph, changed=(), baseline=()):
    covered, edges = facts(manifest, graph)
    links = Counter((module(a), module(b)) for a,b,_,_ in edges if module(a)!=module(b))
    degree = Counter(x for a,b,_,_ in edges for x in (a,b))
    groups = defaultdict(list)
    for path, oid in manifest["blobs"].items():
        groups[oid].append(path)
    return {"commit": manifest["commit"], "indexed_files": len(covered),
            "selected_files": len(manifest["files"]),
            "missing_files": sorted(set(manifest["files"])-covered),
            "nodes": len(graph["nodes"]), "resolved_file_edges": len(edges),
            "module_edges": [[a,b,n] for (a,b),n in sorted(links.items())],
            "coupling_hotspots": degree.most_common(30),
            "import_cycle_components": import_cycles(edges),
            "identical_file_candidates": sorted(sorted(v) for v in groups.values() if len(v)>1),
            "changed_paths": sorted(changed),
            "protected_paths_changed": sorted(p for p in changed if p.startswith(PROTECTED)),
            "potential_dependents": impact(changed, edges | set(baseline)),
            "new_boundary_findings": forbidden(edges-set(baseline)),
            "all_boundary_findings": forbidden(edges),
            "advisory": True}

def html_report(data):
    # Escaped offline view; no JS, network resources or untrusted markup.
    rows = "".join("<tr><td>"+html.escape(a)+"</td><td>"+html.escape(b)+"</td><td>"+str(n)+"</td></tr>" for a,b,n in data["module_edges"])
    return ("<!doctype html><meta charset=utf-8><title>QNext architecture</title>"
            "<h1>QNext module dependencies (advisory)</h1><p>Commit: "+html.escape(data["commit"])+
            "</p><table border=1><tr><th>Source</th><th>Dependency</th><th>Edges</th></tr>"+rows+
            "</table><pre>"+html.escape(json.dumps(data,indent=2))+"</pre>")

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--graph", type=Path, required=True)
    p.add_argument("--baseline", type=Path)
    p.add_argument("--repo", type=Path, default=Path.cwd())
    p.add_argument("--minimum-coverage", type=float, default=0.0)
    p.add_argument("--minimum-file-edges", type=int, default=0)
    p.add_argument("--require-equivalent", type=Path, help="Check cold versus cached structural equality")
    args = p.parse_args()
    m,g = load(args.graph)
    current = {str(path): oid for path,oid,_ in select(args.repo,m["commit"])}
    if current != m["blobs"]:
        p.error("corpus differs from recorded commit")
    changed, old_edges = [], set()
    if args.baseline:
        old, old_graph = load(args.baseline)
        if {str(path): oid for path,oid,_ in select(args.repo,old["commit"])} != old["blobs"]:
            p.error("baseline corpus differs from recorded commit")
        _,old_edges = facts(old,old_graph)
        changed = [x.decode("utf-8","surrogateescape") for x in git(args.repo,"diff","--no-renames","--name-only","-z",old["commit"],m["commit"]).split(b"\0") if x]
    if args.require_equivalent:
        other, other_graph = load(args.require_equivalent)
        if other["blobs"] != m["blobs"] or facts(m,g) != facts(other,other_graph):
            p.error("cold and cached file graphs disagree")
    data = report(m,g,changed,old_edges)
    source = set(m["files"]) - {str(x) for x in CONTEXT}
    covered, _ = facts(m,g)
    if not source or len(source & covered)/len(source) < args.minimum_coverage:
        p.error("source coverage below requested gate")
    if data["resolved_file_edges"] < args.minimum_file_edges:
        p.error("resolved cross-file dependency count below requested gate")
    (args.graph/"qnext-analysis.json").write_text(json.dumps(data,indent=2)+"\n")
    (args.graph/"qnext-architecture.html").write_text(html_report(data))
    print(json.dumps({k:data[k] for k in ("commit","indexed_files","selected_files","nodes","resolved_file_edges","advisory")},indent=2))

if __name__ == "__main__":
    main()
