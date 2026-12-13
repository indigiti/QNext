//go:build !linux

package main

import (
	"errors"
	"io"
)

func admissionReplayCLI(_ []string, _ io.Writer) error {
	return errors.New("durable admission recovery requires Linux")
}
