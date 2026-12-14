//go:build !linux

package observability

func currentProcessResources() *ProcessResources { return nil }
