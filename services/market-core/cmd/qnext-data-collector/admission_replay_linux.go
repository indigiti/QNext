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
	"time"

	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/history/admission"
)

func admissionReplayCLI(args []string, out io.Writer) error {
	if len(args) != 3 || args[2] != "--offline-confirmed" {
		return errors.New("usage: --replay-admission PRIVATE_ROOT JOURNAL_ROOT --offline-confirmed")
	}
	root := args[0]
	lock, err := lockOfflineHistory(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	run := filepath.Join(root, "run")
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
		ok, failure = journal.ReplayOneStrict(store.CommitAdmissionBarOffline)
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

func lockOfflineHistory(root string) (*os.File, error) {
	run := filepath.Join(root, "run")
	for _, dir := range []string{root, run, filepath.Join(root, "storage")} {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real != dir || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
			return nil, errors.New("recovery requires real absolute private directories")
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return nil, errors.New("recovery directory unavailable")
		}
	}
	if err := verifyAdmissionStopped(run); err != nil {
		return nil, err
	}
	// Same stable lock used by the closed-day retirement/restore workers.
	lock, err := os.OpenFile(filepath.Join(run, "storage-days.lock"),
		os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0640)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = lock.Close()
		}
	}()
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New("unsafe storage maintenance lock")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.New("storage maintenance already active")
	}
	if err := verifyAdmissionStopped(run); err != nil {
		return nil, err
	}
	keep = true
	return lock, nil
}

func materializeReferenceCLI(args []string, out io.Writer) error {
	if len(args) != 5 || args[4] != "--offline-confirmed" {
		return errors.New("usage: --materialize-live-reference PRIVATE_ROOT INSTRUMENT TIMEFRAME YYYY-MM-DD --offline-confirmed")
	}
	day, err := time.Parse("2006-01-02", args[3])
	if err != nil {
		return err
	}
	lock, err := lockOfflineHistory(args[0])
	if err != nil {
		return err
	}
	defer lock.Close()
	store := history.New(filepath.Join(args[0], "storage"))
	count, err := store.MaterializeLiveReference(args[1], args[2], day)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"state": "COMPLETE", "materialized": count, "instrument": args[1], "timeframe": args[2], "day": args[3]})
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
