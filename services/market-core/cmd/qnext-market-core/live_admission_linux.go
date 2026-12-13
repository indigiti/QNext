//go:build linux

package main

import (
	"errors"
	"log"
	"os"

	"github.com/indigiti/QNext/services/market-core/internal/history"
	"github.com/indigiti/QNext/services/market-core/internal/history/admission"
)

func configureLiveAdmission(store *history.Store, storageRoot string) error {
	root := os.Getenv("QNEXT_LIVE_ADMISSION_ROOT")
	if root == "" {
		return nil
	}
	if os.Getenv("QNEXT_LIVE_ADMISSION_CERTIFIED") != "1" ||
		os.Getenv("QNEXT_PERMANENT_DEPENDENCY_OMISSION") == "1" ||
		os.Getenv("QNEXT_DIRECT_CANONICAL_ONLY") == "1" ||
		os.Getenv("QNEXT_SHARED_UPSTOX") != "1" {
		return errors.New("live admission requires certified independent device, shared ownership and physical persistence")
	}
	inbox, err := admission.Open(root, storageRoot, 4096)
	if err != nil {
		return err
	}
	if err := store.EnableLiveAdmission(inbox); err != nil {
		_ = inbox.Close()
		return err
	}
	log.Print("independent live history admission active")
	return nil
}
