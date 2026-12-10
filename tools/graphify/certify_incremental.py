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
        src=repo/"services/intelligence/qnext_intelligence"
        src.mkdir(parents=True)
        (src/"a.py").write_text("def f():\n    return 1\n")
        (src/"b.py").write_text("from a import f\ndef g():\n    return f()\n")
        run("git","add",".",cwd=repo)
        run("git","commit","-qm","baseline",cwd=repo)
        def extract(name,*extra):
            run(sys.executable,PILOT,"--repo",repo,"--output",root/name,"--run",*extra,cwd=repo)
        extract("base")
        (src/"a.py").unlink()
        (src/"b.py").write_text("from c import h\ndef g():\n    return h()\n")
        (src/"c.py").write_text("def h():\n    return 2\n")
        run("git","add","-A",cwd=repo)
        run("git","commit","-qm","change",cwd=repo)
        extract("warm","--reuse-cache",root/"base")
        extract("cold")
        run(sys.executable,ANALYSIS,"--repo",repo,"--graph",root/"warm",
            "--baseline",root/"base","--require-equivalent",root/"cold","--minimum-coverage","1",cwd=repo)
        m,g=load(root/"warm")
        covered,edges=facts(m,g)
        assert not any(p.endswith("/a.py") for p in covered)
        assert any(p.endswith("/c.py") for p in covered)
        print("Changed/deleted/new-file warm/cold graph certification: PASS")

if __name__=="__main__":
    main()
