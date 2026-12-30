// Package envcompat centralizes the transition from legacy ARTEX_* environment
// variables to the canonical GHOUL_* names.
package envcompat

import (
	"os"
	"strings"
)

// Lookup returns the effective value and the name of the variable it came from.
// The primary variable wins whenever it is non-empty; otherwise the legacy name
// is used. An empty key means neither variable is set (or both are blank).
func Lookup(primary, legacy string) (value, source string) {
	if v := os.Getenv(primary); strings.TrimSpace(v) != "" {
		return v, primary
	}
	if v := os.Getenv(legacy); strings.TrimSpace(v) != "" {
		return v, legacy
	}
	return "", ""
}

// Get returns the primary environment variable when it is non-empty, otherwise
// it falls back to the legacy name. This keeps existing deployments working
// while new configuration uses the Ghoul prefix.
func Get(primary, legacy string) string {
	v, _ := Lookup(primary, legacy)
	return v
}
