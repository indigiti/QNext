//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/history/admission"
)

func admissionReplayCLI(args []string, out io.Writer) error {
	if len(args) != 3 || args[2] != "--offline-confirmed" {
		return errors.New("usage: --replay-admission PRIVATE_ROOT JOURNAL_ROOT --offline-confirmed")
	}
	root := args[0]
	run := filepath.Join(root, "run")
	for _, dir := range []string{root, run, filepath.Join(root, "storage")} {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real != dir || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
			return errors.New("recovery requires real absolute private directories")
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return errors.New("recovery directory unavailable")
		}
	}
	if err := verifyAdmissionStopped(run); err != nil {
		return err
	}
	// Same stable lock used by the closed-day retirement/restore workers.
	lock, err := os.OpenFile(filepath.Join(run, "storage-days.lock"),
		os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0640)
	if err != nil {
		return err
	}
	defer lock.Close()
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return errors.New("unsafe storage maintenance lock")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("storage maintenance already active")
	}
	if err := verifyAdmissionStopped(run); err != nil {
		return err
	}
	storage := filepath.Join(root, "storage")
	journal, err := admission.Open(args[1], storage, 4096)
	if err != nil {
		return err
	}
	defer journal.Close()
	store := history.New(storage)
	applied := 0
	var failure error
	for journal.Pending() > 0 {
		if failure = verifyAdmissionStopped(run); failure != nil {
			break
		}
		var ok bool
		ok, failure = journal.ReplayOneStrict(store.CommitAdmissionBar)
		if failure != nil {
			break
		}
		if !ok {
			failure = errors.New("pending admission did not replay")
			break
		}
		applied++
	}
	state := "COMPLETE"
	if failure != nil {
		state = "HELD"
	}
	report := map[string]any{"state": state, "acknowledged": applied, "pending": journal.Pending()}
	if failure != nil {
		report["error"] = failure.Error()
	}
	return errors.Join(failure, json.NewEncoder(out).Encode(report))
}

// Managed lifecycle checks are repeated between records. The offline flag
// additionally asserts that all external writers and supervisors are stopped;
// PID files alone cannot prove that an unmanaged process is absent.
func verifyAdmissionStopped(run string) error {
	desired, err := readAdmissionState(filepath.Join(run, "desired-state"))
	if err != nil || desired != "stopped" {
		return errors.New("QNext desired state must be stopped")
	}
	for _, name := range []string{"market-core.pid", "data-collector.pid"} {
		raw, err := readAdmissionState(filepath.Join(run, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		pid, err := strconv.Atoi(raw)
		if err != nil || pid <= 1 {
			return fmt.Errorf("invalid runtime PID: %s", name)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("runtime not confirmed stopped: %s", name)
		}
	}
	return nil
}

func readAdmissionState(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > 32 {
		return "", errors.New("unsafe recovery state file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 33))
	if err != nil || len(raw) > 32 {
		return "", errors.New("invalid recovery state file")
	}
	return strings.TrimSpace(string(raw)), nil
}
