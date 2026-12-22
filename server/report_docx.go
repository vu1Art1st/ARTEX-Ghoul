package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

var exportExcludeStatuses = []string{
	db.FindingFalsePositive, db.FindingDuplicate, db.FindingIgnored, db.FindingRiskAccepted,
}

func reportAssetName(asset *db.Asset) string {
	if asset == nil {
		return ""
	}
	switch asset.Type {
	case "endpoint", "app", "service":
		if asset.URL != "" {
			return asset.URL
		}
		if asset.Domain != "" && asset.Port != nil {
			return fmt.Sprintf("%s:%d", asset.Domain, *asset.Port)
		}
		if asset.IP != "" && asset.Port != nil {
			return fmt.Sprintf("%s:%d", asset.IP, *asset.Port)
		}
	}
	for _, value := range []string{asset.Domain, asset.IP, asset.RootDomain, asset.URL, asset.AppName} {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return fmt.Sprintf("id:%d", asset.ID)
}

func (s *Server) taskReportAssets(taskID int64) (map[string]int, map[string][]string, map[int64]string, error) {
	ids, err := s.m.Assets().TaskAssetIDs(taskID)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(ids) == 0 {
		return map[string]int{}, map[string][]string{}, map[int64]string{}, nil
	}
	assets, err := s.m.Assets().GetByIDs(ids)
	if err != nil {
		return nil, nil, nil, err
	}
	sort.SliceStable(assets, func(i, j int) bool {
		if assets[i].Type != assets[j].Type {
			return assets[i].Type < assets[j].Type
		}
		return assets[i].ID < assets[j].ID
	})
	counts := map[string]int{}
	appendix := map[string][]string{}
	names := make(map[int64]string, len(assets))
	seenNames := map[string]map[string]bool{}
	for _, asset := range assets {
		name := reportAssetName(asset)
		if name == "" {
			continue
		}
		names[asset.ID] = name
		if seenNames[asset.Type] == nil {
			seenNames[asset.Type] = map[string]bool{}
		}
		if seenNames[asset.Type][name] {
			continue
		}
		seenNames[asset.Type][name] = true
		appendix[asset.Type] = append(appendix[asset.Type], name)
		counts[asset.Type]++
	}
	for typ := range appendix {
		sort.Strings(appendix[typ])
	}
	return counts, appendix, names, nil
}

func (s *Server) reportAssetNames(findings []*db.DBFinding) map[int64]string {
	seen := map[int64]bool{}
	var ids []int64
	for _, finding := range findings {
		for _, id := range finding.AssetIDs {
			if id > 0 && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	assets, err := s.m.Assets().GetByIDs(ids)
	if err != nil {
		return nil
	}
	out := make(map[int64]string, len(assets))
	for _, asset := range assets {
		out[asset.ID] = reportAssetName(asset)
	}
	return out
}

func (s *Server) reportRetests(findings []*db.DBFinding) map[int64][]*db.FindingRetest {
	out := map[int64][]*db.FindingRetest{}
	for _, finding := range findings {
		items, err := s.m.pg.ListFindingRetests(finding.ID)
		if err == nil && len(items) > 0 {
			out[finding.ID] = items
		}
	}
	return out
}

func (s *Server) taskCustomerNames(task *Task) string {
	if task == nil || len(task.CompanyIDs) == 0 {
		return ""
	}
	names := make([]string, 0, len(task.CompanyIDs))
	for _, id := range task.CompanyIDs {
		company, err := s.m.pg.Companies().GetCompany(id)
		if err == nil && company != nil {
			names = append(names, company.Name)
		}
	}
	return strings.Join(names, "、")
}

func taskTestWindow(task *Task) string {
	if task == nil || task.FirstRunAt <= 0 {
		return ""
	}
	start := time.Unix(task.FirstRunAt, 0).UTC().Format("2006-01-02 15:04 UTC")
	if task.CompletedAt > 0 {
		return start + " ~ " + time.Unix(task.CompletedAt, 0).UTC().Format("2006-01-02 15:04 UTC")
	}
	return start + " 起（数据截至报告生成时刻）"
}

// artifactImageResolver maps artifact:<finding_evidence.id> to image bytes stored
// either inline as a data URL or in a managed storage_ref. A non-nil owner set
// prevents model-authored artifact references from escaping the findings
// represented by the current document.
func (s *Server) artifactImageResolver(allowedOwners map[int64]bool, taskID string, findingID int64) func(int64) ([]byte, string, bool) {
	return func(id int64) ([]byte, string, bool) {
		var content, storageRef, title, kind, metadata string
		var owner int64
		err := s.m.pg.QueryRow(`SELECT finding_id,content,storage_ref,title,kind,metadata_json::text FROM finding_evidence WHERE id=$1`, id).
			Scan(&owner, &content, &storageRef, &title, &kind, &metadata)
		if err == nil && owner > 0 {
			// finding_evidence 优先；存在的行即使不可用也不回退到 task_artifacts，
			// 避免 ID 碰撞时把任务级附件错误嵌入。
			if allowedOwners != nil && !allowedOwners[owner] {
				return nil, "", false
			}
			if !findingEvidenceIsImage(kind) || !findingEvidenceReportAllowed(metadata) {
				return nil, "", false
			}
			data, err := s.evidenceImageData(content, storageRef)
			if err != nil || len(data) == 0 {
				return nil, "", false
			}
			// 大图先压到 1600px JPEG：20MB 原图直接塞进 docx 会让报告膨胀到几十 MB。
			if len(data) > 2<<20 {
				if small, ok := s.shrinkDocxImage(data); ok {
					data = small
				}
			}
			return data, findingEvidenceTrustCaption(metadata, title), true
		}
		if !agent.TaskArtifactsEnabled() || strings.TrimSpace(taskID) == "" {
			return nil, "", false
		}
		a, err := s.m.pg.GetTaskArtifact(id)
		if err != nil || a == nil || a.TaskID != taskID {
			return nil, "", false
		}
		if findingID > 0 && a.FindingID != findingID {
			return nil, "", false
		}
		data, ok := s.artifactImageData(a)
		if !ok || len(data) == 0 {
			return nil, "", false
		}
		caption := a.Note
		if caption == "" {
			caption = a.Name
		}
		if len(data) > 2<<20 {
			if small, ok := s.shrinkDocxImage(data); ok {
				data = small
			}
		}
		return data, caption, true
	}
}

func findingEvidenceTrustCaption(metadata, title string) string {
	var meta struct {
		Provenance string `json:"provenance"`
		Source     string `json:"source"`
	}
	_ = json.Unmarshal([]byte(metadata), &meta)
	switch strings.ToLower(strings.TrimSpace(meta.Provenance)) {
	case db.FindingCaptureNativeAction, "native_action_rewrite", "native_page", "same_origin_panel":
		return title
	case db.FindingCaptureNavigationReplay:
		return "导航重放截图：" + title
	case db.FindingCaptureRawHTTPExchange:
		return "原始 HTTP 交换证据：" + title
	}
	if strings.EqualFold(strings.TrimSpace(meta.Source), "c2") {
		return title
	}
	if strings.TrimSpace(title) == "" {
		return "待核验截图"
	}
	return "待核验截图：" + title
}

func findingEvidenceReportAllowed(metadata string) bool {
	var meta struct {
		Provenance string `json:"provenance"`
		Source     string `json:"source"`
	}
	_ = json.Unmarshal([]byte(metadata), &meta)
	if strings.EqualFold(strings.TrimSpace(meta.Provenance), "unverified_file") {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(meta.Source), "agent_screenshot")
}

func (s *Server) evidenceImageData(content, storageRef string) ([]byte, error) {
	raw := strings.TrimSpace(content)
	if raw != "" {
		if comma := strings.IndexByte(raw, ','); strings.HasPrefix(raw, "data:") && comma >= 0 {
			raw = raw[comma+1:]
		}
		if data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	return s.readEvidenceStorageRef(storageRef)
}

func (s *Server) readEvidenceStorageRef(storageRef string) ([]byte, error) {
	ref := strings.TrimSpace(storageRef)
	if ref == "" {
		return nil, fmt.Errorf("empty storage_ref")
	}
	if strings.Contains(ref, "://") {
		return nil, fmt.Errorf("unsupported storage_ref scheme")
	}
	root, err := filepath.Abs(s.m.dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Clean(ref)
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("storage_ref escapes evidence root")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() || info.Size() <= 0 || info.Size() > 32<<20 {
		return nil, fmt.Errorf("invalid evidence image size")
	}
	// Re-check after symlink resolution when the host permits it. Some managed
	// Windows temp/data roots deny EvalSymlinks even though the file itself is
	// readable, so fall back to the lexical boundary check above.
	if realRoot, rootErr := filepath.EvalSymlinks(root); rootErr == nil {
		if realPath, pathErr := filepath.EvalSymlinks(path); pathErr == nil {
			rel, relErr := filepath.Rel(realRoot, realPath)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return nil, fmt.Errorf("storage_ref resolves outside evidence root")
			}
			path = realPath
		}
	}
	return os.ReadFile(path)
}

func findingEvidenceIsImage(kind string) bool {
	kind = strings.ToLower(strings.TrimSpace(kind))
	kind = strings.TrimPrefix(kind, "c2_")
	return kind == "screenshot" || kind == "image"
}

func reportReferencesArtifact(markdown string, id int64) bool {
	return strings.Contains(markdown, fmt.Sprintf("](artifact:%d)", id))
}

func (s *Server) attachEvidenceArtifacts(findings []*db.DBFinding) {
	for _, finding := range findings {
		items, err := s.m.pg.ListFindingEvidence(context.Background(), finding.ID)
		if err != nil || len(items) == 0 {
			continue
		}
		var text, reportRefs strings.Builder
		for _, item := range items {
			if findingEvidenceIsImage(item.Kind) {
				if (strings.TrimSpace(item.Content) != "" || strings.TrimSpace(item.StorageRef) != "") &&
					findingEvidenceReportAllowed(string(item.MetadataJSON)) &&
					!reportReferencesArtifact(finding.Report, item.ID) {
					fmt.Fprintf(&reportRefs, "\n\n![%s](artifact:%d)", findingEvidenceTrustCaption(string(item.MetadataJSON), item.Title), item.ID)
				}
			} else {
				if strings.TrimSpace(item.Content) != "" {
					fmt.Fprintf(&text, "\n\n[%s]\n%s", item.Title, item.Content)
				}
			}
		}
		if text.Len() > 0 {
			finding.Evidence += text.String()
		}
		if reportRefs.Len() > 0 {
			finding.Report += reportRefs.String()
		}
	}
}

func findingOwnerSet(findings []*db.DBFinding, cases []report.CaseView) map[int64]bool {
	owners := map[int64]bool{}
	for _, finding := range findings {
		if finding != nil && finding.ID > 0 {
			owners[finding.ID] = true
		}
	}
	for _, item := range cases {
		for _, member := range item.Members {
			if member != nil && member.ID > 0 {
				owners[member.ID] = true
			}
		}
	}
	return owners
}

func (s *Server) attachCaseEvidenceArtifacts(cases []report.CaseView) map[int64][]*db.FindingRetest {
	retests := map[int64][]*db.FindingRetest{}
	for i := range cases {
		var text, reportRefs strings.Builder
		for _, member := range cases[i].Members {
			items, err := s.m.pg.ListFindingEvidence(context.Background(), member.ID)
			if err == nil {
				for _, item := range items {
					if findingEvidenceIsImage(item.Kind) {
						if (strings.TrimSpace(item.Content) != "" || strings.TrimSpace(item.StorageRef) != "") &&
							findingEvidenceReportAllowed(string(item.MetadataJSON)) &&
							!reportReferencesArtifact(cases[i].Case.Report, item.ID) {
							fmt.Fprintf(&reportRefs, "\n\n![%s](artifact:%d)", findingEvidenceTrustCaption(string(item.MetadataJSON), item.Title), item.ID)
						}
					} else if strings.TrimSpace(item.Content) != "" {
						fmt.Fprintf(&text, "\n\n[%s · Finding #%d]\n%s", item.Title, member.ID, item.Content)
					}
				}
			}
			if items, err := s.m.pg.ListFindingRetests(member.ID); err == nil && len(items) > 0 {
				retests[-cases[i].Case.ID] = append(retests[-cases[i].Case.ID], items...)
			}
		}
		if text.Len() > 0 {
			cases[i].Evidence += text.String()
		}
		if reportRefs.Len() > 0 {
			cases[i].Case.Report += reportRefs.String()
		}
	}
	return retests
}

func reportTaskTitle(task *Task) string {
	if task == nil {
		return "渗透测试报告"
	}
	name := strings.TrimSpace(task.Name)
	if name == "" {
		return "渗透测试报告"
	}
	runes := []rune(name)
	if len(runes) > 40 {
		name = string(runes[:40]) + "…"
	}
	return "渗透测试报告 — " + name
}

func reportFindingSeverityCounts(findings []*db.DBFinding) map[string]int {
	counts := map[string]int{}
	for _, finding := range findings {
		counts[strings.ToLower(strings.TrimSpace(finding.Severity))]++
	}
	return counts
}

func reportExportWarnings(findings []*db.DBFinding, cases []report.CaseView) []string {
	seen := map[string]bool{}
	warnings := []string{}
	add := func(message string) {
		if message == "" || seen[message] {
			return
		}
		seen[message] = true
		warnings = append(warnings, message)
	}
	for _, finding := range findings {
		if finding == nil {
			continue
		}
		if strings.TrimSpace(finding.Report) == "" {
			add(fmt.Sprintf("Finding #%d 缺少 Markdown 报告。", finding.ID))
			continue
		}
		if err := report.ValidateDeliveryReportAuto(finding.Report); err != nil {
			add(fmt.Sprintf("Finding #%d 的 Markdown 报告不符合交付结构：%v", finding.ID, err))
		}
		if finding.ReportEvidenceVersion != finding.EvidenceVersion {
			add(fmt.Sprintf("Finding #%d 的报告证据版本落后（报告 %d，当前 %d）。",
				finding.ID, finding.ReportEvidenceVersion, finding.EvidenceVersion))
		}
	}
	for _, item := range cases {
		if item.Case.ReportStale {
			add(fmt.Sprintf("漏洞组 #%d 的成员已变更，统一报告待重新生成。", item.Case.ID))
		}
		if strings.TrimSpace(item.Case.Report) == "" {
			add(fmt.Sprintf("漏洞组 #%d 缺少统一 Markdown 报告。", item.Case.ID))
			continue
		}
		if err := report.ValidateDeliveryReportAuto(item.Case.Report); err != nil {
			add(fmt.Sprintf("漏洞组 #%d 的统一报告不符合交付结构：%v", item.Case.ID, err))
		}
	}
	return warnings
}

func (s *Server) exportTaskDocx(w http.ResponseWriter, r *http.Request) {
	task := s.m.ResolveTask(r.URL.Query().Get("task"))
	if task == nil {
		writeErr(w, 404, "no active task")
		return
	}
	findings, err := s.m.pg.ListFindingsForExport(db.FindingFilter{
		TaskID: task.ID, ExcludeStatuses: exportExcludeStatuses,
	}, nil)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rawFindings := append([]*db.DBFinding(nil), findings...)
	taskNum, _ := strconv.ParseInt(task.ID, 10, 64)
	caseViews, caseMemberIDs, err := s.activeFindingCaseViews(r.Context(), taskNum)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if len(caseMemberIDs) > 0 {
		filtered := findings[:0]
		for _, finding := range findings {
			if !caseMemberIDs[finding.ID] {
				filtered = append(filtered, finding)
			}
		}
		findings = filtered
	}
	caseRetests := s.attachCaseEvidenceArtifacts(caseViews)
	owners := findingOwnerSet(findings, caseViews)
	findings = append(findings, findingCaseViewsAsDBFindings(caseViews)...)
	s.attachEvidenceArtifacts(findings)
	retests := s.reportRetests(findings)
	for findingID, items := range caseRetests {
		retests[findingID] = items
	}
	counts, appendix, assetNames, err := s.taskReportAssets(taskNum)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	title := reportTaskTitle(task)
	goals, _ := task.Store.ListByKind(db.KindGoal, 1000)
	doc := report.BuildTaskDocx(report.TaskDocxInput{
		TaskID:         taskID(task),
		Title:          title,
		Goal:           task.Goal,
		GeneratedAt:    time.Now(),
		AssetCounts:    counts,
		Findings:       findings,
		Goals:          report.GoalLines(goals),
		Coverage:       s.reportCoverage(task),
		FindingCount:   len(rawFindings),
		SeverityCounts: reportFindingSeverityCounts(rawFindings),
		CaseCount:      len(caseViews),
		AssetNames:     assetNames,
		Retests:        retests,
		Warnings:       reportExportWarnings(rawFindings, caseViews),
		Customer:       s.taskCustomerNames(task),
		TestWindow:     taskTestWindow(task),
		AppendixAssets: appendix,
		PageHeader:     title,
		ArtifactImage:  s.artifactImageResolver(owners, task.ID, 0),
	})
	name := fmt.Sprintf("ghoul-report-task%s-%s.docx", task.ID, time.Now().Format("20060102"))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", attachmentDisposition(name))
	w.WriteHeader(http.StatusOK)
	_ = doc.Encode(w)
}

func (s *Server) exportFindingDocx(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "bad finding id")
		return
	}
	finding, err := s.m.pg.GetFinding(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if finding == nil {
		writeErr(w, 404, "finding not found")
		return
	}
	s.attachEvidenceArtifacts([]*db.DBFinding{finding})
	retests, _ := s.m.pg.ListFindingRetests(id)
	customer := ""
	if finding.TaskID != nil {
		if task := s.m.ResolveTask(strconv.FormatInt(*finding.TaskID, 10)); task != nil {
			customer = s.taskCustomerNames(task)
		}
	}
	doc := report.BuildFindingDocx(report.FindingDocxInput{
		Finding:        finding,
		GeneratedAt:    time.Now(),
		AssetNameMap:   s.reportAssetNames([]*db.DBFinding{finding}),
		Retests:        retests,
		Customer:       customer,
		Classification: "内部资料 · 仅限授权方",
		ArtifactImage:  s.artifactImageResolver(map[int64]bool{finding.ID: true}, findingTaskIDString(finding), finding.ID),
	})
	name := findingDocName(finding.ID, finding.Name)
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", attachmentDisposition(name))
	w.WriteHeader(http.StatusOK)
	_ = doc.Encode(w)
}

func taskID(task *Task) int64 {
	if task == nil {
		return 0
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	return id
}

// findingDocName 构造单漏洞报告的下载名（Ported from chu0119/Pojun@53d480c
// server/report_export.go，前缀改为 ghoul）：带编号与漏洞名，名称做文件系统安全化，
// 路径分隔符/控制字符/保留符替换为空格，总长夹紧；名称为空时回退旧的日期格式。
func findingDocName(id int64, title string) string {
	const maxNameRunes = 60
	var b strings.Builder
	for _, r := range strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\t', '\n', '\r':
			return ' '
		}
		if r < 0x20 {
			return -1
		}
		return r
	}, strings.TrimSpace(title)) {
		b.WriteRune(r)
		if b.Len() >= maxNameRunes {
			break
		}
	}
	name := strings.TrimSpace(b.String())
	if name == "" {
		return fmt.Sprintf("ghoul-finding-%d-%s.docx", id, time.Now().Format("20060102"))
	}
	return fmt.Sprintf("ghoul-finding-%d-%s.docx", id, name)
}

// shrinkDocxImage 把大图缩到长边 1600 的 JPEG；失败返回 false 由调用方用原图。
// Ported from chu0119/Pojun@53d480c server/report_export.go
func (s *Server) shrinkDocxImage(data []byte) ([]byte, bool) {
	f, err := os.CreateTemp("", "ghoul-embed-*.img")
	if err != nil {
		return nil, false
	}
	src := f.Name()
	defer os.Remove(src)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return nil, false
	}
	if err := f.Close(); err != nil {
		return nil, false
	}
	dst := src + ".jpg"
	defer os.Remove(dst)
	if err := writeThumbnail(src, dst, 1600); err != nil {
		return nil, false
	}
	out, err := os.ReadFile(dst)
	if err != nil || len(out) == 0 || len(out) >= len(data) {
		return nil, false
	}
	return out, true
}
