package db

import (
	"fmt"
	"testing"
	"time"
)

func TestFeatureFlagAuditAppendOnlyReadback(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer d.Close()

	key := fmt.Sprintf("TEST_G1_1_%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM feature_flag_audit WHERE flag_key=$1`, key) })

	first, err := d.RecordFeatureFlagAudit(FeatureFlagAudit{
		FlagKey: key, SettingKey: "test_key", Action: "resolve", Source: "default",
		EffectiveValue: false, Actor: "tester", RemoteAddr: "127.0.0.1:1", Reason: "initial",
	})
	if err != nil {
		t.Fatalf("record first: %v", err)
	}
	if first.ID <= 0 || first.CreatedAt.IsZero() || first.FlagKey != key || first.Action != "resolve" {
		t.Fatalf("recorded row=%+v", first)
	}
	second, err := d.RecordFeatureFlagAudit(FeatureFlagAudit{
		FlagKey: key, SettingKey: "test_key", Action: "update", Source: "db:test_key",
		EffectiveValue: true, PreviousValue: "", NewValue: "true", Actor: "ARTEX", Reason: "test",
	})
	if err != nil {
		t.Fatalf("record second: %v", err)
	}
	if second.ID <= first.ID {
		t.Fatalf("second id=%d must be greater than first id=%d", second.ID, first.ID)
	}
	latest, err := d.LatestFeatureFlagAudit(key)
	if err != nil || latest == nil {
		t.Fatalf("latest: %v %+v", err, latest)
	}
	if latest.ID != second.ID || !latest.EffectiveValue || latest.Source != "db:test_key" || latest.NewValue != "true" {
		t.Fatalf("latest=%+v, want second row", latest)
	}
	rows, err := d.ListFeatureFlagAudit(key, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != second.ID || rows[1].ID != first.ID {
		t.Fatalf("rows=%+v, want newest-first two rows", rows)
	}
	if missing, err := d.LatestFeatureFlagAudit(key + "_missing"); err != nil || missing != nil {
		t.Fatalf("missing latest=(%+v, %v), want nil,nil", missing, err)
	}
}
