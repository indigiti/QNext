package main

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
)

// An explicit supervisor path retains precedence. Only the standard
// config sibling may be managed through the authenticated control plane.
func managedDirectConfig(marketPath, override string) (path, source, pathID string) {
	if path = strings.TrimSpace(override); path != "" {
		return path, "external", ""
	}
	if marketPath == "" || !filepath.IsAbs(marketPath) {
		return "", "unavailable", ""
	}
	path = filepath.Join(filepath.Dir(marketPath), "qnext-direct-feeds.json")
	return path, "admin", fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
}
