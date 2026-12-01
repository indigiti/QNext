package main

import "testing"

func TestUpstoxPoolPolicy(t *testing.T) {
	t.Setenv("QNEXT_UPSTOX_POOL_MAX_CONNECTIONS", "1")
	t.Setenv("QNEXT_UPSTOX_POOL_KEYS_PER_CONNECTION", "1000")
	t.Setenv("QNEXT_UPSTOX_POOL_PLUS", "0")
	t.Setenv("QNEXT_SHARED_UPSTOX", "1")
	if _, enabled, err := upstoxPoolPolicy(); enabled || err != nil {
		t.Fatalf("default path changed: %v %v", enabled, err)
	}
	t.Setenv("QNEXT_UPSTOX_POOL_MAX_CONNECTIONS", "2")
	if _, enabled, err := upstoxPoolPolicy(); !enabled || err != nil {
		t.Fatalf("valid standard pool rejected: %v %v", enabled, err)
	}
	t.Setenv("QNEXT_SHARED_UPSTOX", "0")
	if _, _, err := upstoxPoolPolicy(); err == nil {
		t.Fatal("legacy collector must not run with pooled transport")
	}
	t.Setenv("QNEXT_SHARED_UPSTOX", "1")
	t.Setenv("QNEXT_UPSTOX_POOL_MAX_CONNECTIONS", "5")
	if _, _, err := upstoxPoolPolicy(); err == nil {
		t.Fatal("standard account allowed five connections")
	}
	t.Setenv("QNEXT_UPSTOX_POOL_PLUS", "1")
	if _, enabled, err := upstoxPoolPolicy(); !enabled || err != nil {
		t.Fatalf("valid Plus policy rejected: %v %v", enabled, err)
	}
}
