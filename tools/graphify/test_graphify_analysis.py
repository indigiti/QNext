import unittest
from graphify_analysis import facts, impact, report, html_report, import_cycles

class AnalysisTest(unittest.TestCase):
    def setUp(self):
        self.a="apps/workspace/src/main.ts"
        self.b="services/market-core/internal/a.go"
        self.c="apps/workspace/src/view.ts"
        self.m={"commit":"abc","files":[self.a,self.b,self.c],"blobs":{self.a:"x",self.b:"y",self.c:"x"}}
        self.g={"directed":False,"nodes":[{"id":i,"source_file":f} for i,f in enumerate(self.m["files"])],
                "links":[{"source":1,"target":0,"_src":0,"_tgt":1,"relation":"calls","confidence":"EXTRACTED"},
                         {"source":2,"target":0,"_src":2,"_tgt":0,"relation":"imports","confidence":"EXTRACTED"},
                         {"source":0,"target":2,"relation":"calls"}]}
    def test_direction_and_impact(self):
        _, edges=facts(self.m,self.g)
        self.assertEqual(len(edges),3)
        self.assertIn((self.a,self.c,"calls","UNKNOWN"),edges)
        self.assertEqual(impact([self.b],edges),sorted([self.a,self.c]))
        r=report(self.m,self.g,[self.b])
        self.assertEqual(len(r["new_boundary_findings"]),1)
        self.assertEqual(r["identical_file_candidates"],[sorted([self.a,self.c])])
        self.assertIn("module dependencies",html_report(r))
    def test_deleted_dependency(self):
        _, old=facts(self.m,self.g)
        self.g["links"]=[]
        r=report(self.m,self.g,[self.b],old)
        self.assertEqual(r["potential_dependents"],sorted([self.a,self.c]))
    def test_unresolved_graph_rejected(self):
        with self.assertRaises(ValueError):
            facts(self.m,{"nodes":[],"links":[]})

    def test_import_cycles(self):
        edges={(self.a,self.b,"imports","EXTRACTED"),(self.b,self.a,"imports_from","EXTRACTED"),(self.c,self.a,"imports","EXTRACTED")}
        self.assertEqual(import_cycles(edges),[sorted([self.a,self.b])])

    def test_exported_direction(self):
        self.g["links"]=[{"source":0,"target":1,"relation":"imports","confidence":"EXTRACTED"}]
        _,edges=facts(self.m,self.g)
        self.assertEqual(impact([self.b],edges),[self.a])
        self.assertEqual(impact([self.a],edges),[])
