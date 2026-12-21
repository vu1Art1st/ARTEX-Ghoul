// Adapted from BaaRai/ARTEX@95c5cea agent/untrusted_boundary_test.go for the
// approved default-off GHOUL_/ARTEX_ feature switch.
package agent

import "testing"

func TestUntrustedBoundaryEnabled(t *testing.T) {
	t.Setenv("GHOUL_UNTRUSTED_BOUNDARY", "")
	t.Setenv("ARTEX_UNTRUSTED_BOUNDARY", "")
	if UntrustedBoundaryEnabled() {
		t.Fatal("default must be off")
	}
	t.Setenv("GHOUL_UNTRUSTED_BOUNDARY", "on")
	if !untrustedBoundaryEnabled() {
		t.Fatal("on must enable")
	}
	t.Setenv("GHOUL_UNTRUSTED_BOUNDARY", "off")
	t.Setenv("ARTEX_UNTRUSTED_BOUNDARY", "on")
	if UntrustedBoundaryEnabled() {
		t.Fatal("GHOUL off must win over ARTEX on")
	}
}
