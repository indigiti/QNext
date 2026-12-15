//go:build linux

package observability

import (
	"testing"
	"time"
)

func TestResourceValue(t *testing.T) {
	raw := "VmRSS: 123 kB\nread_bytes: 0\nwrite_bytes: 456\n"
	for _, tc := range []struct {
		key, unit string
		want      uint64
	}{
		{"VmRSS:", "kB", 123},
		{"read_bytes:", "", 0},
		{"write_bytes:", "", 456},
	} {
		got := resourceValue(raw, tc.key, tc.unit)
		if got == nil || *got != tc.want {
			t.Fatalf("%s: %v", tc.key, got)
		}
	}
	for _, raw := range []string{"VmRSS: -1 kB", "VmRSS: 123 MB", "VmRSS: 123", "VmRSS: 18446744073709551616 kB", ""} {
		if resourceValue(raw, "VmRSS:", "kB") != nil {
			t.Fatalf("invalid resource evidence accepted: %q", raw)
		}
	}
}

func TestProcessResourcesCached(t *testing.T) {
	first := currentProcessResources()
	second := currentProcessResources()
	if first == nil || second == nil || first.AtMS != second.AtMS || first.Goroutines <= 0 {
		t.Fatal("resource sampling not coalesced")
	}
	now := time.Now()
	sample := sampleProcessResources(now)
	if sample.AtMS != now.UnixMilli() || sample.CPUTimeUS == nil {
		t.Fatal("process evidence unavailable")
	}
}
