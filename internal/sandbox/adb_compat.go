package sandbox

import (
	"net"
	"os"
	"strings"
)

// ADBDeviceConfigured reports whether static ADB endpoint/serial env is set.
func ADBDeviceConfigured() bool {
	raw := strings.TrimSpace(os.Getenv("ARTEX_ADB_ENDPOINTS"))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("GHOUL_ADB_ENDPOINTS"))
	}
	if raw == "" {
		return false
	}
	hasEndpoint := false
	for _, f := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if _, _, err := net.SplitHostPort(strings.TrimSpace(f)); err == nil {
			hasEndpoint = true
			break
		}
	}
	if !hasEndpoint {
		return false
	}
	serial := strings.TrimSpace(os.Getenv("ARTEX_ADB_SERIAL"))
	if serial == "" {
		serial = strings.TrimSpace(os.Getenv("GHOUL_ADB_SERIAL"))
	}
	return serial != ""
}
