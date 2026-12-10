import unittest
from source_audit import duplicates, branch_score

class SourceAuditTest(unittest.TestCase):
    def test_duplicate_windows(self):
        raw=b"\n".join(("line %d"%i).encode() for i in range(12))
        found=duplicates([("one.go",raw),("two.go",raw)])
        self.assertEqual(len(found),1)
        self.assertEqual(len(found[0]["locations"]),2)
        self.assertEqual(duplicates([("one.go",raw),("two.go",b"other")]),[])
    def test_nested_function_excluded(self):
        class N:
            def __init__(self,kind,*children):
                self.type=kind
                self.named_children=children
        root=N("function",N("if_statement"),N("function",N("if_statement")))
        self.assertEqual(branch_score(root,{"function"}),2)
