package agent

import "testing"

func TestCoverageLedgerToolGateDefaultOff(t *testing.T) {
	t.Setenv("GHOUL_COVERAGE_LEDGER", "")
	t.Setenv("ARTEX_COVERAGE_LEDGER", "")
	ts := NewToolSet(nil, "worker")
	if names := toolNames(ts.WorkerTools()); names["record_coverage"] {
		t.Fatalf("coverage tool enabled by default: %v", names)
	}
	t.Setenv("GHOUL_COVERAGE_LEDGER", "on")
	if names := toolNames(ts.WorkerTools()); !names["record_coverage"] {
		t.Fatalf("enabled coverage tools missing record_coverage: %v", names)
	}
}
