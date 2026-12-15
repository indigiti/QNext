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
	t.Setenv("QNEXT_CANONICAL_POLICY_MANAGED", "0")
	t.Setenv("QNEXT_SHARED_UPSTOX", "1")
	t.Setenv("QNEXT_DIRECT_CANONICAL_ONLY", "0")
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

func TestManagedDependencyCutoverDoesNotRereadAdminPolicy(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.Mkdir(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "storage-policy.json"), []byte(`{"schema":"QNEXT.STORAGE.POLICY/1","canonical_dependency_from_utc":"2026-12-16"}`), 0600); err != nil {
		t.Fatal(err)
	}
	storage := filepath.Join(root, "storage")
	t.Setenv("QNEXT_CANONICAL_POLICY_MANAGED", "1")
	t.Setenv("QNEXT_PERMANENT_DEPENDENCY_OMISSION", "0")
	if requested, from, err := DependencyCutover(storage); requested || !from.IsZero() || err != nil {
		t.Fatal("managed gate bypassed by Admin policy")
	}
	t.Setenv("QNEXT_PERMANENT_DEPENDENCY_OMISSION", "1")
	t.Setenv("QNEXT_PERMANENT_DEPENDENCY_FROM_UTC", "2026-12-15")
	if requested, from, err := DependencyCutover(storage); !requested || from.Format("2006-01-02") != "2026-12-15" || err != nil {
		t.Fatal("managed cutover changed after supervisor resolution")
	}
	t.Setenv("QNEXT_CANONICAL_POLICY_MANAGED", "0")
	t.Setenv("QNEXT_SHARED_UPSTOX", "0")
	if requested, from, err := DependencyCutover(storage); !requested || !from.IsZero() || err == nil {
		t.Fatal("legacy split writer accepted explicit cutover")
	}
}
