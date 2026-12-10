"""Verify changed/deleted/new-file warm and cold indexing on a tiny synthetic repository."""
import subprocess
import sys
import tempfile
from pathlib import Path
from graphify_analysis import load, facts

PILOT = Path(__file__).with_name("graphify_pilot.py").resolve()
ANALYSIS = Path(__file__).with_name("graphify_analysis.py").resolve()

def run(*args, cwd):
    subprocess.run([str(a) for a in args], cwd=cwd, check=True)

def main():
    with tempfile.TemporaryDirectory(prefix="qnext-graphify-cert-") as tmp:
        root=Path(tmp)
        repo=root/"repo"
        repo.mkdir()
        run("git","init","-q",cwd=repo)
        run("git","config","user.name","Graphify Test",cwd=repo)
        run("git","config","user.email","graphify@example.invalid",cwd=repo)
        src=repo/"apps/workspace/src"
        src.mkdir(parents=True)
        (src/"a.ts").write_text("export function f() { return 1; }\n")
        (src/"b.ts").write_text("import { f } from \"./a\";\nexport function g() { return f(); }\n")
        run("git","add",".",cwd=repo)
        run("git","commit","-qm","baseline",cwd=repo)
        def extract(name,*extra):
            run(sys.executable,PILOT,"--repo",repo,"--output",root/name,"--run",*extra,cwd=repo)
        extract("base")
        (src/"a.ts").unlink()
        (src/"b.ts").write_text("import { h } from \"./c\";\nexport function g() { return h(); }\n")
        (src/"c.ts").write_text("export function h() { return 2; }\n")
        run("git","add","-A",cwd=repo)
        run("git","commit","-qm","change",cwd=repo)
        extract("warm","--reuse-cache",root/"base")
        extract("cold")
        run(sys.executable,ANALYSIS,"--repo",repo,"--graph",root/"warm",
            "--baseline",root/"base","--require-equivalent",root/"cold","--minimum-coverage","1","--minimum-file-edges","1",cwd=repo)
        m,g=load(root/"warm")
        covered,edges=facts(m,g)
        assert not any(p.endswith("/a.ts") for p in covered)
        assert any(p.endswith("/c.ts") for p in covered)
        assert any(a.endswith("/b.ts") and b.endswith("/c.ts") for a,b,_,_ in edges), "expected b -> c dependency missing"
        old_m,old_g=load(root/"base")
        assert any(a.endswith("/b.ts") and b.endswith("/a.ts") for a,b,_,_ in facts(old_m,old_g)[1]), "expected b -> a baseline dependency missing"
        print("Changed/deleted/new-file warm/cold graph certification: PASS")

if __name__=="__main__":
    main()
