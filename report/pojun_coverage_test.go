package report

import (
	"strings"
	"testing"
	"time"
)

func TestPojunCoverageSectionMarkdownAndDocx(t *testing.T) {
	cov := &CoverageSection{Assets: 5, Tested: 3, InProgress: 1, Findings: 1, Note: "note", Rows: []CoverageRow{{Dimension: "注入", AssetType: "endpoint", Untested: 2, Samples: "a.example"}}}
	md := Markdown(Input{Title: "t", Goal: "g", GeneratedAt: time.Unix(0, 0), Coverage: cov})
	if !strings.Contains(md, "## 覆盖与排除") || !strings.Contains(md, "范围内资产：**5**") || !strings.Contains(md, "a.example") {
		t.Fatalf("markdown missing coverage: %s", md)
	}
	doc := BuildTaskDocx(TaskDocxInput{Title: "t", Goal: "g", GeneratedAt: time.Unix(0, 0), Coverage: cov})
	if doc == nil {
		t.Fatal("nil docx")
	}
	if Markdown(Input{Title: "t", GeneratedAt: time.Unix(0, 0)}) != Markdown(Input{Title: "t", GeneratedAt: time.Unix(0, 0)}) {
		t.Fatal("nondeterministic")
	}
	if strings.Contains(Markdown(Input{Title: "t", GeneratedAt: time.Unix(0, 0)}), "覆盖与排除") {
		t.Fatal("nil coverage must omit section")
	}
}
