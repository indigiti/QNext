//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestAdmissionReplayRequiresStoppedRuntimeAndSeparateDevice(t *testing.T) {
	root := t.TempDir()
	run := filepath.Join(root, "run")
	for _, dir := range []string{run, filepath.Join(root, "storage")} {
		if err := os.Mkdir(dir, 0750); err != nil {
			t.Fatal(err)
		}
	}
	desired := filepath.Join(run, "desired-state")
	pid := filepath.Join(run, "market-core.pid")
	if err := os.WriteFile(desired, []byte("running"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := verifyAdmissionStopped(run); err == nil {
		t.Fatal("running desired state accepted")
	}
	if err := os.WriteFile(desired, []byte("stopped"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pid, []byte(strconv.Itoa(os.Getpid())), 0640); err != nil {
		t.Fatal(err)
	}
	if err := verifyAdmissionStopped(run); err == nil {
		t.Fatal("active runtime accepted")
	}
	if err := os.Remove(pid); err != nil {
		t.Fatal(err)
	}
	if err := verifyAdmissionStopped(run); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := admissionReplayCLI([]string{root, t.TempDir()}, &out); err == nil {
		t.Fatal("missing offline confirmation accepted")
	}
	if err := admissionReplayCLI([]string{root, t.TempDir(), "--offline-confirmed"}, &out); err == nil {
		t.Fatal("same-device journal accepted")
	}
}
