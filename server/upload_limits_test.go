// C5 测试：上传体积双上限（单文件/单附件上限，超限 413）。
package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceUploadRejectsOversizeFile(t *testing.T) {
	s, token, _ := workspaceFixture(t)
	old := maxWorkspaceFileSize
	maxWorkspaceFileSize = 8
	t.Cleanup(func() { maxWorkspaceFileSize = old })
	w := workspaceRequest(s, token, s.wsUpload, workspaceUploadRequest(t, "", "big.txt", "0123456789"))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize workspace file: status=%d body=%s, want 413", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(s.m.dir, "big.txt")); !os.IsNotExist(err) {
		t.Fatalf("oversize file must not be saved, stat err=%v", err)
	}
	// 未超限仍成功。
	w = workspaceRequest(s, token, s.wsUpload, workspaceUploadRequest(t, "", "ok.txt", "12345678"))
	if w.Code != http.StatusOK {
		t.Fatalf("within-limit upload: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatUploadRejectsOversizeAttachment(t *testing.T) {
	old := maxChatFileSize
	maxChatFileSize = 8
	t.Cleanup(func() { maxChatFileSize = old })
	s := &Server{m: &Manager{dir: t.TempDir()}}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/chat/upload?scope=session&id=s1", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	s.chatUpload(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize chat attachment: status=%d body=%s, want 413", rec.Code, rec.Body.String())
	}
	if entries, err := os.ReadDir(filepath.Join(s.m.dir, "sessions", "s1", "uploads")); err == nil && len(entries) != 0 {
		t.Fatalf("oversize attachment must not be saved: %v", entries)
	}
}
