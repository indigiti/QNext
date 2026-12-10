"""Bounded source audit: exact normalized line windows and branch-node complexity proxy."""
import argparse
from collections import defaultdict
import hashlib
import importlib
import json
from pathlib import Path
from graphify_pilot import git, select, CONTEXT

GRAMMARS = {
    ".go": ("tree_sitter_go","language",{"function_declaration","method_declaration","func_literal"}),
    ".ts": ("tree_sitter_typescript","language_typescript",{"function_declaration","generator_function_declaration","arrow_function","function_expression","generator_function","method_definition"}),
    ".tsx": ("tree_sitter_typescript","language_tsx",{"function_declaration","generator_function_declaration","arrow_function","function_expression","generator_function","method_definition"}),
    ".js": ("tree_sitter_javascript","language",{"function_declaration","generator_function_declaration","arrow_function","function_expression","generator_function","method_definition"}),
    ".jsx": ("tree_sitter_javascript","language",{"function_declaration","generator_function_declaration","arrow_function","function_expression","generator_function","method_definition"}),
    ".mjs": ("tree_sitter_javascript","language",{"function_declaration","generator_function_declaration","arrow_function","function_expression","generator_function","method_definition"}),
    ".cjs": ("tree_sitter_javascript","language",{"function_declaration","generator_function_declaration","arrow_function","function_expression","generator_function","method_definition"}),
    ".php": ("tree_sitter_php","language_php",{"function_definition","method_declaration","anonymous_function","arrow_function"}),
    ".py": ("tree_sitter_python","language",{"function_definition","lambda"}),
}
BRANCHES = {"if_statement","elif_clause","else_if_clause","for_statement","for_in_statement",
            "foreach_statement","while_statement","do_statement","catch_clause","except_clause",
            "expression_case","type_case","communication_case","switch_case","case_statement",
            "case_clause","ternary_expression","conditional_expression","if_clause"}

def duplicates(sources, width=12, limit=30):
    windows = defaultdict(list)
    for path, raw in sources:
        lines = [(i+1,line.strip()) for i,line in enumerate(raw.splitlines()) if line.strip()]
        for i in range(len(lines)-width+1):
            block = b"\n".join(line for _,line in lines[i:i+width])
            digest = hashlib.sha256(block).hexdigest()
            if len(windows[digest]) < 20:
                windows[digest].append([path,lines[i][0],lines[i+width-1][0]])
    # Repeated windows are candidates, not unique duplicate blocks.
    result = [{"hash":h,"locations":loc} for h,loc in windows.items()
              if len({x[0] for x in loc})>1]
    return sorted(result,key=lambda x:(-len(x["locations"]),x["hash"]))[:limit]

def branch_score(node, functions):
    count=1
    todo=list(node.named_children)
    while todo:
        n=todo.pop()
        if n.type in functions:
            continue
        if n.type in BRANCHES:
            count+=1
        if n.type in {"binary_expression","boolean_operator"}:
            operator=n.child_by_field_name("operator")
            if operator and operator.type in {"&&","||","and","or"}:
                count+=1
        todo.extend(n.named_children)
    return count

def complexity(path, raw, parsers):
    from tree_sitter import Language, Parser
    suffix=Path(path).suffix.lower()
    mod, factory, functions=GRAMMARS[suffix]
    if suffix not in parsers:
        language=Language(getattr(importlib.import_module(mod),factory)())
        parsers[suffix]=Parser(language)
    root=parsers[suffix].parse(raw).root_node
    todo=[root]
    scores=[]
    while todo:
        n=todo.pop()
        if n.type in functions:
            scores.append({"path":path,"line":n.start_point[0]+1,
                           "kind":n.type,"branch_proxy":branch_score(n,functions)})
        todo.extend(n.named_children)
    return root.has_error,scores

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--repo",type=Path,default=Path.cwd())
    p.add_argument("--ref",default="HEAD")
    p.add_argument("--output",type=Path,required=True)
    a=p.parse_args()
    repo=Path(git(a.repo,"rev-parse","--show-toplevel").decode().strip()).resolve()
    out=a.output.resolve()
    if repo==out or repo in out.parents or out.exists():
        p.error("output must be a new file outside repository")
    commit=git(repo,"rev-parse","--verify","--end-of-options",a.ref+"^{commit}").decode().strip()
    items=[(str(path),git(repo,"cat-file","blob",oid)) for path,oid,_ in select(repo,commit) if path not in CONTEXT]
    parsers={}
    scores=[]
    parse_errors=[]
    for path,raw in items:
        error,rows=complexity(path,raw,parsers)
        if error:
            parse_errors.append(path)
        scores.extend(rows)
    result={"commit":commit,"source_files":len(items),"functions":len(scores),
            "parse_error_files":parse_errors,"branch_proxy_hotspots":sorted(scores,key=lambda x:(-x["branch_proxy"],x["path"],x["line"]))[:50],
            "duplicate_window_candidates":duplicates(items),"advisory":True}
    out.write_text(json.dumps(result,indent=2)+"\n")
    print(json.dumps({k:result[k] for k in ("commit","source_files","functions","advisory")},indent=2))
    if not scores:
        p.error("no callable source nodes found")

if __name__=="__main__":
    main()
