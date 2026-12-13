// Ported from RuoJi6/ARTEX@c556195 server/list_pagination_test.go，按本仓库
// 「参数驱动分页」的语义调整：不传分页参数 = 旧的完整列表。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func TestParseListPageParams(t *testing.T) {
	p, l, o := parseListPageParams(url.Values{}, 50, 200)
	if p != 1 || l != 50 || o != 0 {
		t.Fatalf("defaults got (%d,%d,%d)", p, l, o)
	}
	p, l, o = parseListPageParams(url.Values{"page": {"3"}, "limit": {"20"}}, 50, 200)
	if p != 3 || l != 20 || o != 40 {
		t.Fatalf("page+limit got (%d,%d,%d)", p, l, o)
	}
	p, l, o = parseListPageParams(url.Values{"size": {"999"}, "page": {"0"}}, 50, 200)
	if p != 1 || l != 200 || o != 0 {
		t.Fatalf("clamp got (%d,%d,%d)", p, l, o)
	}
	p, l, o = parseListPageParams(url.Values{"offset": {"40"}, "limit": {"20"}}, 50, 200)
	if p != 3 || l != 20 || o != 40 {
		t.Fatalf("offset got (%d,%d,%d)", p, l, o)
	}
	if listPageRequested(url.Values{"q": {"x"}}) {
		t.Fatal("q alone must not mean pagination")
	}
	if !listPageRequested(url.Values{"limit": {"2"}}) {
		t.Fatal("limit must mean pagination")
	}
}

func TestListEndpointsPaginationAndLegacyCompat(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()

	// 任务名带本次运行的时间戳：共享测试库里有历史 run 的残留行，固定前缀会
	// 让按 q 过滤的 total 漂移。
	tag := fmt.Sprintf("pagination-test-%d-", time.Now().UnixNano())
	var createdTaskIDs []int64
	defer func() {
		for _, id := range createdTaskIDs {
			_ = m.pg.DeleteTask(id)
		}
	}()
	for i := 1; i <= 5; i++ {
		task, err := m.CreateTask(fmt.Sprintf("%s%d", tag, i), "goal", nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := strconv.ParseInt(task.ID, 10, 64); err == nil {
			createdTaskIDs = append(createdTaskIDs, id)
		}
	}
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	getJSON := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.listTasks(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 {
			t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		return rec
	}

	// 旧行为：不带分页参数 → 全量，且不带 page/page_size 字段。
	var legacy struct {
		Tasks    []TaskDTO `json:"tasks"`
		Total    int       `json:"total"`
		AllTotal int       `json:"all_total"`
		Page     int       `json:"page"`
	}
	if err := json.Unmarshal(getJSON("/api/tasks").Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.Tasks) < 5 || legacy.Total < 5 || legacy.Page != 0 {
		t.Fatalf("unexpected legacy list: len=%d total=%d page=%d", len(legacy.Tasks), legacy.Total, legacy.Page)
	}

	// 带参数 → 分页信封。
	var page1, page2 struct {
		Tasks   []TaskDTO `json:"tasks"`
		Total   int       `json:"total"`
		Page    int       `json:"page"`
		HasMore bool      `json:"has_more"`
	}
	if err := json.Unmarshal(getJSON("/api/tasks?q="+url.QueryEscape(tag)+"&page=1&limit=2").Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(getJSON("/api/tasks?q="+url.QueryEscape(tag)+"&page=2&limit=2").Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if page1.Total != 5 || len(page1.Tasks) != 2 || !page1.HasMore {
		t.Fatalf("unexpected page1: total=%d len=%d has_more=%v", page1.Total, len(page1.Tasks), page1.HasMore)
	}
	if page2.Total != 5 || len(page2.Tasks) != 2 || !page2.HasMore {
		t.Fatalf("unexpected page2: total=%d len=%d has_more=%v", page2.Total, len(page2.Tasks), page2.HasMore)
	}
	if page1.Tasks[0].ID == page2.Tasks[0].ID {
		t.Fatalf("pages overlapped: %s", page1.Tasks[0].ID)
	}
}

func TestConversationsPaginationAndLegacyCompat(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	s := &Server{m: m, chatBusy: map[string]bool{}}
	var ids []int64
	defer func() {
		for _, id := range ids {
			_ = m.pg.DeleteConversation(id)
		}
	}()
	for i := 1; i <= 3; i++ {
		c, err := m.pg.CreateConversation("auto", fmt.Sprintf("pg-conv-%d", i), nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	var legacy struct {
		Conversations []json.RawMessage `json:"conversations"`
		Page          int               `json:"page"`
	}
	rec := httptest.NewRecorder()
	s.pgListConversations(rec, httptest.NewRequest("GET", "/api/conversations", nil))
	if rec.Code != 200 {
		t.Fatalf("legacy conversations status=%d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.Conversations) < 3 || legacy.Page != 0 {
		t.Fatalf("legacy conversations: len=%d page=%d", len(legacy.Conversations), legacy.Page)
	}

	var page struct {
		Conversations []json.RawMessage `json:"conversations"`
		Total         int               `json:"total"`
		HasMore       bool              `json:"has_more"`
	}
	rec = httptest.NewRecorder()
	s.pgListConversations(rec, httptest.NewRequest("GET", "/api/conversations?q=pg-conv-&page=1&limit=2", nil))
	if rec.Code != 200 {
		t.Fatalf("paged conversations status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Conversations) != 2 || !page.HasMore {
		t.Fatalf("unexpected conversations page: total=%d len=%d has_more=%v", page.Total, len(page.Conversations), page.HasMore)
	}
}

func TestCompaniesPaginationAndLegacyArray(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	s := &Server{m: m}
	cs := s.companyStore()
	var ids []int64
	defer func() {
		for _, id := range ids {
			_ = cs.DeleteCompany(id)
		}
	}()
	for i := 1; i <= 3; i++ {
		id, _, err := cs.UpsertCompany(fmt.Sprintf("pg-company-%d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rec := httptest.NewRecorder()
	s.listCompanies(rec, httptest.NewRequest("GET", "/api/companies", nil))
	if rec.Code != 200 {
		t.Fatalf("legacy companies status=%d", rec.Code)
	}
	var legacy []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("legacy /api/companies must stay a bare array: %v", err)
	}
	if len(legacy) < 3 {
		t.Fatalf("legacy companies short: %d", len(legacy))
	}
	var page struct {
		Items   []json.RawMessage `json:"items"`
		Total   int               `json:"total"`
		HasMore bool              `json:"has_more"`
	}
	rec = httptest.NewRecorder()
	s.listCompanies(rec, httptest.NewRequest("GET", "/api/companies?q=pg-company-&page=1&limit=2", nil))
	if rec.Code != 200 {
		t.Fatalf("paged companies status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 2 || !page.HasMore {
		t.Fatalf("unexpected companies page: total=%d len=%d has_more=%v", page.Total, len(page.Items), page.HasMore)
	}
}
