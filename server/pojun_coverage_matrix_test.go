package server

import "testing"

func TestCoverageMatrixEnvFlag(t *testing.T) {
	t.Setenv("GHOUL_COVERAGE_MATRIX", "")
	t.Setenv("ARTEX_COVERAGE_MATRIX", "")
	if _, ok := coverageMatrixEnvEnabled(); ok {
		t.Fatal("unset must defer to setting")
	}
	t.Setenv("GHOUL_COVERAGE_MATRIX", "on")
	if b, ok := coverageMatrixEnvEnabled(); !ok || !b {
		t.Fatal("on must enable")
	}
	t.Setenv("GHOUL_COVERAGE_MATRIX", "off")
	t.Setenv("ARTEX_COVERAGE_MATRIX", "on")
	if b, ok := coverageMatrixEnvEnabled(); !ok || b {
		t.Fatal("GHOUL off must win")
	}
}
