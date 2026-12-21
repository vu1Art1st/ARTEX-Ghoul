package db

import "testing"

func TestCoverageLedgerAndFrontierFull(t *testing.T) {
	dsn, _, err := DSN()
	if err != nil || dsn == "" {
		t.Skip("no test database configured")
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTask("coverage-full-test", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID) })
	as := d.Assets()
	if err := as.RecordCoverage(task.ID, CoverageEntry{Surface: "http://coverage.example/", RiskArea: "SQL Injection", Outcome: OutcomeNoIssueFound, Evidence: "GET /", Reason: "tested"}); err != nil {
		t.Fatal(err)
	}
	ledger, err := as.CoverageLedger(task.ID)
	if err != nil || ledger == nil || len(ledger.Entries) != 1 {
		t.Fatalf("ledger=%+v err=%v", ledger, err)
	}
	if ledger.Entries[0].RiskArea != "sql injection" && ledger.Entries[0].RiskArea == "" {
		t.Fatalf("risk area=%q", ledger.Entries[0].RiskArea)
	}
	if _, _, err := as.RefreshFrontierFromTaskAssets(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := as.CoverageFrontierSummary(task.ID, 10); err != nil {
		t.Fatal(err)
	}
}
