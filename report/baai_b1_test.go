package report

import (
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestProofStrengthRenderedWithoutFabrication(t *testing.T) {
	f := &db.DBFinding{
		ID: 77, Severity: "high", Name: "proof demo", Status: "confirmed",
		PoELevel: 3, VerificationStatus: db.VerificationVerified, VerificationNote: "quote verified",
		ConfidenceRationale: "bound response body rules out benign cause", Counterevidence: "safe path blocked",
		TrafficCount: 2, CreatedAt: time.Now(),
	}
	md := FindingsMarkdown([]*db.DBFinding{f}, time.Now())
	for _, want := range []string{
		"- **Finding record**: #77",
		"- **Verification**: Verified",
		"- **PoE level**: 3",
		"- **Proof**: 2 bound traffic exchange(s)",
		"- **Verification note**: quote verified",
		"**Confidence rationale**:",
		"**Counterevidence**:",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("findings markdown missing %q:\n%s", want, md)
		}
	}
	single := SingleFindingMarkdown(f, time.Now())
	if !strings.Contains(single, "- **Verification**: Verified") {
		t.Fatalf("single markdown missing proof strength:\n%s", single)
	}
	// A zero-value row must honestly say Unverified / POE 0 / no bound traffic;
	// it must not invent a verification note or attestation.
	empty := &db.DBFinding{ID: 78, Severity: "low", Name: "unproven", CreatedAt: time.Now()}
	md = FindingsMarkdown([]*db.DBFinding{empty}, time.Now())
	for _, want := range []string{"- **Verification**: Unverified", "- **PoE level**: 0", "- **Proof**: no bound traffic evidence"} {
		if !strings.Contains(md, want) {
			t.Fatalf("empty proof metadata missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "Verification note") || strings.Contains(md, "Confidence rationale") {
		t.Fatalf("missing attestations must not render headings:\n%s", md)
	}
	q := qualityFromDBFinding(f)
	if !q.ReportStale() && f.Report != "" {
		t.Fatal("stale predicate mismatch")
	}
	if staleReportNotice(true) == "" {
		t.Fatal("stale notice missing")
	}
}
