package retention

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDependencyCutoverPolicy(t *testing.T) {
	root := t.TempDir()
	storage := filepath.Join(root, "storage")
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QNEXT_PERMANENT_DEPENDENCY_OMISSION", "1")
	t.Setenv("QNEXT_PERMANENT_DEPENDENCY_FROM_UTC", "2026-12-15")
	path := filepath.Join(config, "storage-policy.json")
	for _, tc := range []struct {
		raw, want string
		requested bool
		fail      bool
	}{
		{"", "2026-12-15", true, false},
		{`{"schema":"QNEXT.STORAGE.POLICY/1"}`, "2026-12-15", true, false},
		{`{"schema":"QNEXT.STORAGE.POLICY/1","canonical_dependency_from_utc":"off"}`, "", false, false},
		{`{"schema":"QNEXT.STORAGE.POLICY/1","canonical_dependency_from_utc":"2026-12-16"}`, "2026-12-16", true, false},
		{`{"schema":"QNEXT.STORAGE.POLICY/1","canonical_dependency_from_utc":"2026-02-30"}`, "", true, true},
		{`{"schema":"wrong"}`, "", true, true},
	} {
		if tc.raw != "" {
			if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
		}
		requested, from, err := DependencyCutover(storage)
		if requested != tc.requested || (err != nil) != tc.fail {
			t.Fatalf("%s: requested=%t error=%v", tc.raw, requested, err)
		}
		if tc.want != "" && from.Format("2006-01-02") != tc.want {
			t.Fatalf("%s: %s != %s", tc.raw, from, tc.want)
		}
		if tc.want == "" && !from.IsZero() {
			t.Fatal("disabled or invalid policy supplied cutover")
		}
	}
}
