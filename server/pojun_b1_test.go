package server

import (
	"strings"
	"testing"
)

func TestAttachmentDisposition(t *testing.T) {
	if got := attachmentDisposition("report.docx"); got != `attachment; filename="report.docx"` {
		t.Fatalf("ascii disposition = %q", got)
	}
	got := attachmentDisposition("ghoul-finding-12-越权.docx")
	if !strings.Contains(got, "filename*=UTF-8''") {
		t.Fatalf("non-ASCII name must use RFC 5987 filename*: %q", got)
	}
	// ASCII fallback must not contain raw non-ASCII bytes.
	namePart := strings.SplitN(strings.SplitN(got, "filename*=", 2)[0], "filename=", 2)[1]
	for _, r := range namePart {
		if r > 0x7e || r < 0x20 {
			t.Fatalf("ascii fallback contains non-ASCII rune %q: %q", r, got)
		}
	}
}
