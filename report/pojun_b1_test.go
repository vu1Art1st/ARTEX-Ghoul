package report

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
)

func TestCleanTextAndTruncateUTF8(t *testing.T) {
	in := "ok\x00\x08\x0b\x0c\x0e\x1f\x7f\t\n\r" + string([]byte{0xff, 0xfe})
	got := cleanText(in)
	if strings.ContainsAny(got, "\x00\x08\x0b\x0c\x0e\x1f\x7f") {
		t.Fatalf("control chars survived: %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("invalid UTF-8 survived: %q", got)
	}
	if !strings.Contains(got, "\t\n\r") {
		t.Fatalf("tab/newline/cr must be kept: %q", got)
	}
	if cleanText(got) != got {
		t.Fatal("cleanText is not idempotent")
	}

	// A 4-byte rune followed by more bytes: truncating in the middle must not split it.
	s := strings.Repeat("汉", 10)
	for max := 1; max < len(s); max++ {
		tr := truncateUTF8(s, max)
		if !utf8.ValidString(tr) {
			t.Fatalf("truncateUTF8(%d) produced invalid UTF-8: %q", max, tr)
		}
		if len(tr) > max {
			t.Fatalf("truncateUTF8(%d) len=%d > max", max, len(tr))
		}
	}
	if truncateUTF8("abc", 0) != "" {
		t.Fatal("maxBytes<=0 must return empty")
	}
}

func TestDocxEscSanitizesBeforeXML(t *testing.T) {
	got := esc("a\x00b\x1f & <tag>")
	if strings.ContainsAny(got, "\x00\x1f") {
		t.Fatalf("control chars leaked into OOXML: %q", got)
	}
	if !strings.Contains(got, "&amp; &lt;tag&gt;") {
		t.Fatalf("XML escaping broken: %q", got)
	}
}

func TestFindingFilenameTruncatesOnRuneBoundary(t *testing.T) {
	f := &db.DBFinding{ID: 7, Severity: "high", Name: strings.Repeat("汉", 100)}
	name := FindingFilename(f)
	if !utf8.ValidString(name) {
		t.Fatalf("filename is not valid UTF-8: %q", name)
	}
	if !strings.HasSuffix(name, ".md") {
		t.Fatalf("filename missing .md: %q", name)
	}
	if len(name) > 123 {
		t.Fatalf("filename too long: %d", len(name))
	}
}

func TestGoalsRenderInMarkdownAndDocx(t *testing.T) {
	nodes := []*db.Node{
		{State: "met", Payload: []byte(`{"text":"拿到管理员权限"}`)},
		{State: "open", Payload: []byte(`{"text":"导出用户数据","criteria":"可导出 100 条"}`)},
		{State: "open", Payload: []byte(`{}`)}, // skipped: no text
	}
	goals := GoalLines(nodes)
	if len(goals) != 2 {
		t.Fatalf("goal lines = %d, want 2", len(goals))
	}
	met, total := GoalTally(goals)
	if met != 1 || total != 2 {
		t.Fatalf("tally = %d/%d, want 1/2", met, total)
	}
	md := Markdown(Input{Title: "t", Goal: "g", GeneratedAt: time.Now(), Goals: goals})
	for _, want := range []string{"## 目标达成情况", "已证明达成：**1**", "未全部达成", "拿到管理员权限", "验收标准：可导出 100 条"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
	var buf bytes.Buffer
	if err := BuildTaskDocx(TaskDocxInput{Title: "t", GeneratedAt: time.Now(), Goals: goals}).Encode(&buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var doc string
	for _, zf := range zr.File {
		if zf.Name == "word/document.xml" {
			rc, _ := zf.Open()
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			rc.Close()
			doc = b.String()
		}
	}
	for _, want := range []string{"目标达成情况", "拿到管理员权限", "已证明达成 1 个"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("docx missing %q", want)
		}
	}
	// nil goals must omit the section entirely (legacy reports unchanged)
	legacy := Markdown(Input{Title: "t", Goal: "g", GeneratedAt: time.Now()})
	if strings.Contains(legacy, "目标达成情况") {
		t.Fatal("nil goals must not render the goals section")
	}
}

func TestFindingsMarkdownSanitizesControlChars(t *testing.T) {
	f := &db.DBFinding{ID: 1, Severity: "info", Name: "x", Summary: "bad\x00text"}
	for _, out := range []string{
		FindingsMarkdown([]*db.DBFinding{f}, time.Now()),
		SingleFindingMarkdown(f, time.Now()),
	} {
		if strings.ContainsRune(out, '\x00') {
			t.Fatal("control char leaked into findings markdown")
		}
	}
}
