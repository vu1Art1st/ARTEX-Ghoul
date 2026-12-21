// Ported from BaaRai/ARTEX@95c5cea report/quality.go (proof-strength rendering helpers)
package report

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// Quality is the proof-strength descriptor of one finding: how far exploitation
// actually reached (PoE), whether the claim was machine-verified, what was tried
// and did not work, why the conclusion still holds, and how many traffic
// exchanges are bound to it as evidence.
type Quality struct {
	PoE                   int
	Verification          string
	VerificationNote      string
	ConfidenceRationale   string
	Counterevidence       string
	TrafficCount          int
	RecordID              int64
	Report                string
	EvidenceVersion       int64
	ReportEvidenceVersion int64
	Missing               bool
	Unavailable           bool
}

// ReportStale reports whether the stored report predates the evidence it describes.
func (q Quality) ReportStale() bool {
	return reportStale(q.Report, q.EvidenceVersion, q.ReportEvidenceVersion)
}

func reportStale(report string, evidenceVersion, reportEvidenceVersion int64) bool {
	return report != "" && evidenceVersion != reportEvidenceVersion
}

// qualityFromDBFinding builds a Quality from a standalone findings row.
func qualityFromDBFinding(f *db.DBFinding) Quality {
	if f == nil {
		return Quality{Missing: true}
	}
	return Quality{
		PoE:                   f.PoELevel,
		Verification:          f.VerificationStatus,
		VerificationNote:      f.VerificationNote,
		ConfidenceRationale:   f.ConfidenceRationale,
		Counterevidence:       f.Counterevidence,
		TrafficCount:          f.TrafficCount,
		RecordID:              f.ID,
		Report:                f.Report,
		EvidenceVersion:       f.EvidenceVersion,
		ReportEvidenceVersion: f.ReportEvidenceVersion,
	}
}

// qualityBullets renders the proof-strength bullets (record id, PoE level,
// verification state, bound evidence count, verification note). Missing and
// unreadable records have no known proof level or traffic count.
func qualityBullets(q Quality, showCount bool) string {
	var b strings.Builder
	if q.Unavailable {
		b.WriteString("- **Verification**: unknown (quality lookup failed — proof strength unavailable)\n\n")
		return b.String()
	}
	if q.Missing {
		b.WriteString("- **Verification**: not assessed (no finding record — quality fields unavailable)\n\n")
		return b.String()
	}
	if q.RecordID > 0 {
		fmt.Fprintf(&b, "- **Finding record**: #%d\n", q.RecordID)
	}
	fmt.Fprintf(&b, "- **Verification**: %s\n", verificationLabel(q.Verification))
	fmt.Fprintf(&b, "- **PoE level**: %d\n", q.PoE)
	if showCount {
		if q.TrafficCount > 0 {
			fmt.Fprintf(&b, "- **Proof**: %d bound traffic exchange(s)\n", q.TrafficCount)
		} else {
			b.WriteString("- **Proof**: no bound traffic evidence\n")
		}
	}
	if note := oneLine(q.VerificationNote); note != "" {
		fmt.Fprintf(&b, "- **Verification note**: %s\n", note)
	}
	b.WriteString("\n")
	return b.String()
}

// qualityNarrative renders the two prose attestations, each only when written.
func qualityNarrative(q Quality) string {
	if q.Missing || q.Unavailable {
		return ""
	}
	var b strings.Builder
	if strings.TrimSpace(q.ConfidenceRationale) != "" {
		fmt.Fprintf(&b, "**Confidence rationale**:\n\n%s\n\n", q.ConfidenceRationale)
	}
	if strings.TrimSpace(q.Counterevidence) != "" {
		fmt.Fprintf(&b, "**Counterevidence**:\n\n%s\n\n", q.Counterevidence)
	}
	return b.String()
}

// staleReportNotice is the one warning both surfaces print when evidence moved.
func staleReportNotice(stale bool) string {
	if !stale {
		return ""
	}
	return "> **Outdated report** — The evidence has changed; the detailed report needs updating.\n\n"
}

// verificationLabel renders a verification state for a human-readable document.
func verificationLabel(s string) string {
	switch s {
	case "", db.VerificationUnverified:
		return "Unverified"
	case db.VerificationVerified:
		return "Verified"
	case db.VerificationBlocked:
		return "Blocked"
	case db.VerificationNotAssessed:
		return "Not assessed"
	case db.VerificationFalsePositive:
		return "False positive"
	}
	return s
}

// oneLine collapses a note onto a single line so it can sit inside a bullet.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// writeQualityDocx renders proof-strength bullets and optional attestations
// through the existing DOCX helpers so task and single-finding reports agree.
func writeQualityDocx(d *Docx, f *db.DBFinding) {
	q := qualityFromDBFinding(f)
	for _, line := range strings.Split(strings.TrimSpace(qualityBullets(q, true)), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if line != "" {
			d.Bullet(line)
		}
	}
	if strings.TrimSpace(q.ConfidenceRationale) != "" {
		d.P("Confidence rationale:" + q.ConfidenceRationale)
	}
	if strings.TrimSpace(q.Counterevidence) != "" {
		d.P("Counterevidence:" + q.Counterevidence)
	}
}
