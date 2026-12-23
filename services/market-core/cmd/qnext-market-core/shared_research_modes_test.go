package main

import "testing"

func TestSharedResearchModesDefaultAndRollback(t *testing.T) {
	for _, tc := range []struct {
		canonical string
		parallel  string
		wantMode  string
		wantWrite bool
		wantError bool
	}{
		{"", "", "auto", true, false},
		{"auto", "1", "auto", true, false},
		{"1", "1", "1", true, false},
		{"0", "0", "0", false, false},
		{"invalid", "", "", false, true},
		{"auto", "invalid", "", false, true},
	} {
		mode, parallel, err := sharedResearchModes(tc.canonical, tc.parallel)
		if (err != nil) != tc.wantError || mode != tc.wantMode || parallel != tc.wantWrite {
			t.Fatalf("mode %q/%q: got %q/%v/%v", tc.canonical, tc.parallel, mode, parallel, err)
		}
	}
}

func TestSharedResearchTickFlow(t *testing.T) {
	for _, tc := range []struct {
		value     string
		want      bool
		wantError bool
	}{
		{"", false, false},
		{"0", false, false},
		{"1", true, false},
		{" 1 ", true, false},
		{"auto", false, true},
		{"true", false, true},
	} {
		got, err := sharedResearchTickFlow(tc.value)
		if got != tc.want || (err != nil) != tc.wantError {
			t.Fatalf("tick flow %q: got %v/%v", tc.value, got, err)
		}
	}
}
