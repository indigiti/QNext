//go:build !linux

package main

import (
	"errors"
	"os"

	"github.com/indigiti/QNext/services/market-core/internal/history"
)

func configureLiveAdmission(_ *history.Store, _ string) error {
	if os.Getenv("QNEXT_LIVE_ADMISSION_ROOT") != "" {
		return errors.New("live independent admission requires Linux")
	}
	return nil
}
