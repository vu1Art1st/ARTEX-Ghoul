// Compact coverage chapter (BaaRai B4 adaptation).
package report

import (
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func CoverageSection(entries []db.CoverageEntry, frontier []db.CoverageFrontierCell) string {
	if len(entries) == 0 && len(frontier) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 覆盖情况\n\n")
	b.WriteString("未登记的风险类别视为未检查，不因缺少发现推断为无问题。\n\n")
	if len(entries) > 0 {
		b.WriteString("| 风险类别 | 结论 | 说明 |\n| --- | --- | --- |\n")
		sort.Slice(entries, func(i, j int) bool { return entries[i].RiskClass < entries[j].RiskClass })
		for _, e := range entries {
			b.WriteString("| " + strings.ReplaceAll(e.RiskClass, "|", "\\|") + " | " + strings.ReplaceAll(e.Outcome, "|", "\\|") + " | " + strings.ReplaceAll(strings.ReplaceAll(e.Note, "|", "\\|"), "\n", " ") + " |\n")
		}
	}
	if len(frontier) > 0 {
		b.WriteString("\n覆盖前沿：\n\n")
		for _, c := range frontier {
			b.WriteString("- " + c.Surface + " / " + c.RiskArea + "：" + c.State + "\n")
		}
	}
	return b.String()
}
