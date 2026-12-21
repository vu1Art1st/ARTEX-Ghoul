package agent

import (
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/internal/envcompat"
)

// Host-injected resolvers for runtime feature toggles stored in settings.
// Env vars GHOUL_* (legacy ARTEX_*) always win when explicitly set.
var (
	TaskArtifactsEnabledFn     func() bool
	VisionEnabledFn            func() bool
	CoverageLedgerEnabledFn    func() bool
	UntrustedBoundaryEnabledFn func() bool
	AntipollEnabledFn          func() bool
)

func flagFromEnv(name string) (bool, bool) {
	v := strings.TrimSpace(envcompat.Get("GHOUL_"+name, "ARTEX_"+name))
	if v == "" {
		return false, false
	}
	if b, err := strconv.ParseBool(v); err == nil {
		return b, true
	}
	switch strings.ToLower(v) {
	case "on", "yes":
		return true, true
	case "off", "no":
		return false, true
	default:
		return false, true
	}
}

func featureFlag(name string, fn func() bool) bool {
	if b, ok := flagFromEnv(name); ok {
		return b
	}
	if fn != nil {
		return fn()
	}
	return false
}

func VisionEnabled() bool         { return featureFlag("VISION", VisionEnabledFn) }
func CoverageLedgerEnabled() bool { return featureFlag("COVERAGE_LEDGER", CoverageLedgerEnabledFn) }
func UntrustedBoundaryEnabled() bool {
	return featureFlag("UNTRUSTED_BOUNDARY", UntrustedBoundaryEnabledFn)
}
func AntipollEnabled() bool { return featureFlag("ANTIPOLL", AntipollEnabledFn) }

func untrustedBoundaryEnabled() bool { return UntrustedBoundaryEnabled() }
