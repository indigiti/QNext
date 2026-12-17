package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// okxGoldRequested allows Admin → Market Data to persist the gold setting
// without writing secrets, editing systemd units, or changing index config.
// When the admin file exists it takes precedence over the legacy env flag.
func okxGoldRequested(marketConfigPath string) (bool, error) {
	return okxMarketRequested(marketConfigPath, "okx-xauusd.json", "QNEXT_OKX_XAUUSD")
}

func okxSwapRequested(marketConfigPath string) (bool, error) {
	return okxMarketRequested(marketConfigPath, "okx-xauusdt.json", "QNEXT_OKX_XAUUSDT")
}

func okxMarketRequested(marketConfigPath string, filename string, envFlag string) (bool, error) {
	enabled, _, err := okxMarketRecording(marketConfigPath, filename, envFlag)
	return enabled, err
}

func okxMarketRecording(marketConfigPath, filename, envFlag string) (bool, bool, error) {
	fallback := strings.TrimSpace(os.Getenv(envFlag)) == "1"
	if strings.TrimSpace(marketConfigPath) == "" {
		return fallback, false, nil
	}
	path := filepath.Join(filepath.Dir(marketConfigPath), filename)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fallback, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("read OKX gold admin config: %w", err)
	}
	var setting struct {
		Enabled  *bool           `json:"enabled"`
		Record1s json.RawMessage `json:"record_1s,omitempty"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&setting); err != nil {
		return false, false, fmt.Errorf("invalid OKX gold admin config: %w", err)
	}
	if setting.Enabled == nil {
		return false, false, errors.New("OKX gold config requires boolean enabled")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return false, false, errors.New("OKX gold config must contain exactly one JSON object")
	}
	var record1s bool
	if len(setting.Record1s) != 0 {
		switch string(setting.Record1s) {
		case "true":
			record1s = true
		case "false":
		default:
			return false, false, errors.New("OKX config requires boolean record_1s")
		}
	}
	return *setting.Enabled, record1s, nil
}
