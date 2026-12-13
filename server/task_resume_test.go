// Ported from RuoJi6/ARTEX@c556195（P9 原地恢复/重开）的接口级验证。
package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResumeTaskEndpoint(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	task, err := m.CreateTask("resume-test", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = m.pg.DeleteTask(task.ExpID)
	}()
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())

	// 不存在的任务 → 404
	req := httptest.NewRequest("POST", "/api/tasks/99999999/resume", nil)
	req.SetPathValue("id", "99999999")
	rec := httptest.NewRecorder()
	s.resumeTaskHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("missing task status=%d body=%s", rec.Code, rec.Body.String())
	}

	var result struct {
		Status string `json:"status"`
		Queued bool   `json:"queued"`
	}
	resume := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/tasks/"+task.ID+"/resume", nil)
		req.SetPathValue("id", task.ID)
		rec := httptest.NewRecorder()
		s.resumeTaskHTTP(rec, req)
		return rec
	}

	// 新建任务在 Engine 里通常已经跑起来了：正在运行 → 409 且明确说明无需恢复，
	// 不会新建重复任务；若尚未启动则准入成功返回 running/queued。
	rec = resume()
	switch rec.Code {
	case 200:
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != "running" && result.Status != "queued" {
			t.Fatalf("unexpected resume status %q", result.Status)
		}
	case 409:
		var payload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		if !strings.Contains(payload.Error, "运行") {
			t.Fatalf("unexpected 409 body %q", payload.Error)
		}
	default:
		t.Fatalf("resume status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 暂停后恢复 → 必须 200，且状态回到 running/queued。
	if _, err := s.applyTaskControl(task, "pause"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	rec = resume()
	if rec.Code != 200 {
		t.Fatalf("resume after pause status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "running" && result.Status != "queued" {
		t.Fatalf("unexpected status after pause/resume %q", result.Status)
	}
}
