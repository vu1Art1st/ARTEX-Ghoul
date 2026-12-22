// Compact report chapter adapted to full db.CoverageLedger (BaaRai B4).
package report

import (
	"strings"

	"github.com/Autumn-27/artex/db"
)

func LedgerCoverageSection(l *db.CoverageLedger) string {
	if l == nil || (len(l.Entries) == 0 && len(l.Gaps) == 0) {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 覆盖情况\n\n")
	b.WriteString("未登记的风险类别视为未检查，不因缺少发现推断为无问题。\n\n")
	if len(l.Entries) > 0 {
		b.WriteString("| Surface | 风险类别 | 结论 | 依据 |\n| --- | --- | --- | --- |\n")
		for _, e := range l.Entries {
			b.WriteString("| " + strings.ReplaceAll(e.Surface, "|", "\\|") + " | " + strings.ReplaceAll(e.RiskArea, "|", "\\|") + " | " + strings.ReplaceAll(e.Outcome, "|", "\\|") + " | " + strings.ReplaceAll(strings.ReplaceAll(e.Evidence, "|", "\\|"), "\n", " ") + " |\n")
		}
	}
	if len(l.Gaps) > 0 {
		b.WriteString("\n未覆盖/待补齐：\n\n")
		for _, g := range l.Gaps {
			b.WriteString("- " + g.String() + "\n")
		}
	}
	return b.String()
}
