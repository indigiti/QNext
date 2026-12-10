import unittest
from audit_baseline import summarize

class BaselineTest(unittest.TestCase):
    def setUp(self):
        self.a="apps/workspace/src/a.ts"
        self.b="apps/workspace/src/b.ts"
        self.m={"commit":"x","files":[self.a,self.b]}
        self.g={"directed":False,"nodes":[{"id":"a","source_file":self.a},{"id":"b","source_file":self.b}],
                "links":[{"source":"a","target":"b","relation":"calls","confidence":"EXTRACTED"}]}
        self.r={"commit":"x","resolved_file_edges":1,"identical_file_candidates":[],"import_cycle_components":[],
                "coupling_hotspots":[],"all_boundary_findings":[]}
        self.s={"commit":"x","functions":2,"parse_error_files":[],"duplicate_window_candidates":[],"branch_proxy_hotspots":[]}
    def test_candidates_are_advisory(self):
        r=summarize(self.m,self.g,self.r,self.s)
        self.assertTrue(r["advisory"])
        self.assertEqual(r["GA1_no_resolved_incoming_candidates"]["sample"],[self.a])
        self.assertEqual(r["GA10_live_certification"],"not performed")
    def test_reject_mismatched_commit(self):
        self.s["commit"]="y"
        with self.assertRaises(ValueError):
            summarize(self.m,self.g,self.r,self.s)
    def test_reject_empty_graph(self):
        self.g["links"]=[]
        with self.assertRaises(ValueError):
            summarize(self.m,self.g,self.r,self.s)
