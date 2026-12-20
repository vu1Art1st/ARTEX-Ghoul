// Ported from IcebergN2026/artex-ld@f89a374 db/exploration.go
// intent_review.go：审核域的意图查询与版本化写回（proposed / rejected / 预审元数据）。
// 主要函数/类型：
//   - ProposedPendingFilter / RejectedReviewFilter：待审与驳回待修订的单一过滤片段。
//   - HasProposedIntent / HasRejectedIntent / ProposedIntents / RejectedIntents / FreshPendingIntents。
//   - ApproveIntentAt / ApprovePrescreenPass / RequestRevisionAt / SetReviewNoteAt /
//     SetPrescreenVerdict / SetPrescreenPassNote：全部走 expected_version 乐观锁 CAS。
//   - AddProposedIntent / TasksWithProposed / ListIntentsPageWithSources。
// 与源的差异：源把上述函数放在 db/exploration.go、db/tasks.go、db/exploration_sources.go；
// 本仓库为共享文件只加不改的纪律，独立成文件，函数体保持原逻辑。
package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// withTx 在单个事务内执行 fn，fn 返回 nil 时提交、否则回滚。
func (s *ExplorationStore) withTx(fn func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// strOf/intOf 读 payload map 的弱类型字段。
func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// truncateRunes 按字符数截断（审核意见统一上限用）。
func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max])
}

// proposedPendingCols 生成审核域【待审】过滤片段（§3.6：单一过滤器，全链路复用）：
// state='proposed' + executor='review' 占位 + review_status='pending'。
// alias 为空时不加表前缀（exploration_nodes 单表查询）；COALESCE 兼容未迁移的旧行
// （无 review_status 键视为 pending）。
func proposedPendingCols(alias string) string {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	return p + `kind='intent' AND ` + p + `state='proposed' AND ` + p + `payload->>'executor'='review' AND COALESCE(` + p + `payload->>'review_status','pending')='pending'`
}

// rejectedCols 生成审核域【被驳回待修订】过滤片段：planner 修订 loop 专用。
func rejectedCols(alias string) string {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	return p + `kind='intent' AND ` + p + `state='proposed' AND ` + p + `payload->>'executor'='review' AND ` + p + `payload->>'review_status'='rejected'`
}

// ProposedPendingFilter / RejectedReviewFilter 是无限定前缀形态（单表查询用）。
var (
	ProposedPendingFilter = proposedPendingCols("")
	RejectedReviewFilter  = rejectedCols("")
)

// 审核写路径哨兵错误（§8.1）：调用方据此区分 404/409/422。
var (
	// ErrIntentNotFound 意图不存在（或不属于本探索）。
	ErrIntentNotFound = errors.New("intent not found")
	// ErrNotPendingReview 意图不在待审态（已被处置/批准/驳回/取消）。
	ErrNotPendingReview = errors.New("intent is not pending review")
	// ErrStaleVersion expected_version 与当前 content_version 不一致（写前已被他人改动）。
	ErrStaleVersion = errors.New("stale intent version")
	// ErrNoteRequired 驳回/修订意见为空，且该意图也没有可复用的既有批注。
	ErrNoteRequired = errors.New("review note required")
)

// HasProposedIntent 报告本探索是否存在待审意图（pending）。planner 心跳抑制（S3）与
// goalless 判定（S4）共用：有待审意图 = 人在决策环里，不算空转、不重复派单。
func (s *ExplorationStore) HasProposedIntent() (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes
WHERE exploration_id=$1 AND `+ProposedPendingFilter+`)`, s.expID).Scan(&exists)
	return exists, err
}

// HasRejectedIntent 报告是否存在被驳回待修订的意图（§4.2.4：goalless 例外判据）。
func (s *ExplorationStore) HasRejectedIntent() (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes
WHERE exploration_id=$1 AND `+RejectedReviewFilter+`)`, s.expID).Scan(&exists)
	return exists, err
}

// ProposedIntents 按优先级列出全部待审意图（pending），供审核面板/审核 API 使用。
func (s *ExplorationStore) ProposedIntents(limit int) ([]*Node, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+nodeCols+` FROM exploration_nodes
WHERE exploration_id=$1 AND `+ProposedPendingFilter+`
ORDER BY priority DESC, id ASC LIMIT $2`, s.expID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

// RejectedIntents 按最近驳回顺序列出被驳回待修订的意图（planner 修订 loop 与面板角标用）。
func (s *ExplorationStore) RejectedIntents(limit int) ([]*Node, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+nodeCols+` FROM exploration_nodes
WHERE exploration_id=$1 AND `+RejectedReviewFilter+`
ORDER BY id DESC LIMIT $2`, s.expID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

// FreshPendingIntents 列出需要（重）审的待审意图（§3.4 fresh 判据 SQL 下推）：
// 从未审过（无 reviewed_version 键）或审后正文又变过（reviewed_version < content_version）。
// 预审轮/自动处置轮只处理 fresh 集合，审过且未变的不再重复消耗 LLM。
func (s *ExplorationStore) FreshPendingIntents(limit int) ([]*Node, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT `+nodeCols+` FROM exploration_nodes
WHERE exploration_id=$1 AND `+ProposedPendingFilter+`
  AND (payload->>'reviewed_version' IS NULL
       OR COALESCE((payload->>'reviewed_version')::int, -1) < content_version)
ORDER BY priority DESC, id ASC LIMIT $2`, s.expID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

// 【二开·审核流 PR3】版本化审核写回（§8.1）：所有审核处置走 expected_version CAS。
// 版本翻转只有三种会推 content_version：正文编辑、pending→rejected、rejected→pending（§8.2）；
// 批准转 open 是状态机迁移也推版本；review_note/pre_review/reviewed_version 属审核元数据，不推版本。

// ApproveIntentAt 批准待审意图：proposed→open，expectedVersion 乐观锁（§2.9.4）。
// 真实执行器只在此时由 payload.pending_executor 转正得到（有则转正，无则删除 executor 占位键），
// 不再接受外部 executor 参数（§8：执行器只在批准瞬间定型）。
// 返回 false=已不在待审态或版本冲突（调用方可用 DiagnoseRevisionMiss 区分）。
func (s *ExplorationStore) ApproveIntentAt(id int64, expectedVersion int) (bool, error) {
	return s.approveIntentAt(id, expectedVersion, false)
}

// ApprovePrescreenPass 预审 pass 专用批准（§3.3.1）：与 ApproveIntentAt 同事务完成，
// 额外记审计字段 pre_review='pass'、reviewed_version=<审到的版本>，并清空 review_note。
func (s *ExplorationStore) ApprovePrescreenPass(id int64, expectedVersion int) (bool, error) {
	return s.approveIntentAt(id, expectedVersion, true)
}

func (s *ExplorationStore) approveIntentAt(id int64, expectedVersion int, prescreenAudit bool) (bool, error) {
	var ok bool
	err := s.withTx(func(tx *sql.Tx) error {
		// 锁行并读当前 payload（FOR UPDATE 挡住并发处置）。
		var payload []byte
		var curVersion int
		var state string
		if err := tx.QueryRow(`SELECT payload::text, content_version, state FROM exploration_nodes
WHERE id=$1 AND exploration_id=$2 FOR UPDATE`, id, s.expID).Scan(&payload, &curVersion, &state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrIntentNotFound
			}
			return err
		}
		m := map[string]any{}
		if len(payload) > 0 {
			_ = json.Unmarshal(payload, &m)
		}
		// CAS：必须仍是 pending 待审且版本未变。
		if state != "proposed" || strOf(m["executor"]) != "review" || reviewStatusOf(m) != "pending" {
			return ErrNotPendingReview
		}
		if curVersion != expectedVersion {
			return ErrStaleVersion
		}
		// 执行器转正：pending_executor → executor；无则删 executor 占位键。
		if pe := strOf(m["pending_executor"]); pe != "" {
			m["executor"] = pe
		} else {
			delete(m, "executor")
		}
		delete(m, "pending_executor")
		delete(m, "review_status")
		if prescreenAudit {
			m["pre_review"] = "pass"
			m["reviewed_version"] = curVersion
			delete(m, "review_note")
		}
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE exploration_nodes
SET state='open', payload=$3::json, content_version=content_version+1
WHERE id=$1 AND exploration_id=$2`, id, s.expID, string(raw)); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return ok, nil
}

// RequestRevisionAt 驳回待审意图退回修订（§8.1.1）：state 保持 proposed，review_status 翻为
// 'rejected'，记 review_note/reviewed_version/revision_count+1，content_version+1（版本翻转）。
// note 取值优先级：新填 > 既有 payload.review_note > ErrNoteRequired；统一截断 2000 字。
// executor/pending_executor 保持不动（修订后重送仍走同一目标执行器，除非 update_intent 改）。
// ok=false 时 err 经 diagnoseRevisionMiss 细分为 NotFound/NotPending/StaleVersion。
func (s *ExplorationStore) RequestRevisionAt(id int64, note string, expectedVersion int) (summary string, newVersion int, ok bool, err error) {
	note = truncateRunes(strings.TrimSpace(note), 2000)
	err = s.withTx(func(tx *sql.Tx) error {
		var payload []byte
		var curVersion int
		if e := tx.QueryRow(`SELECT payload::text, content_version FROM exploration_nodes
WHERE id=$1 AND exploration_id=$2 FOR UPDATE`, id, s.expID).Scan(&payload, &curVersion); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return ErrIntentNotFound
			}
			return e
		}
		m := map[string]any{}
		if len(payload) > 0 {
			_ = json.Unmarshal(payload, &m)
		}
		summary = strOf(m["summary"])
		effNote := note
		if effNote == "" {
			effNote = truncateRunes(strings.TrimSpace(strOf(m["review_note"])), 2000)
		}
		if effNote == "" {
			return ErrNoteRequired
		}
		m["review_status"] = "rejected"
		m["review_note"] = effNote
		m["reviewed_version"] = curVersion
		m["revision_count"] = intOf(m["revision_count"]) + 1
		raw, e := json.Marshal(m)
		if e != nil {
			return e
		}
		res, e := tx.Exec(`UPDATE exploration_nodes
SET payload=$3::json, content_version=content_version+1
WHERE id=$1 AND exploration_id=$2 AND `+ProposedPendingFilter+` AND content_version=$4`,
			id, s.expID, string(raw), expectedVersion)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return s.diagnoseRevisionMiss(tx, id, expectedVersion)
		}
		newVersion = expectedVersion + 1
		ok = true
		return nil
	})
	return summary, newVersion, ok, err
}

// SetReviewNoteAt 写人工批注（§8.1）：审核元数据，不推 content_version；带 pending 闸门与版本 CAS。
func (s *ExplorationStore) SetReviewNoteAt(id int64, note string, expectedVersion int) (bool, error) {
	var ok bool
	err := s.withTx(func(tx *sql.Tx) error {
		res, e := tx.Exec(`UPDATE exploration_nodes
SET payload=jsonb_set(payload::jsonb, '{review_note}', to_jsonb($3::text), true)::json
WHERE id=$1 AND exploration_id=$2 AND `+ProposedPendingFilter+` AND content_version=$4`,
			id, s.expID, note, expectedVersion)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return s.diagnoseRevisionMiss(tx, id, expectedVersion)
		}
		ok = true
		return nil
	})
	return ok, err
}

// SetPrescreenVerdict 预审 revise 落账（§3.3.1）：保持 pending，写 pre_review='revise'、
// review_note=优化建议、reviewed_version=审到的版本；审核元数据不推 content_version。
// 版本 CAS 保证"审的就是这份稿"：预审期间正文被改（版本已变）则整条丢弃。
func (s *ExplorationStore) SetPrescreenVerdict(id int64, note string, expectedVersion int) (bool, error) {
	var ok bool
	err := s.withTx(func(tx *sql.Tx) error {
		res, e := tx.Exec(`UPDATE exploration_nodes
SET payload=(payload::jsonb
    || jsonb_build_object('pre_review','revise','review_note',$3::text,'reviewed_version',$4::int))::json
WHERE id=$1 AND exploration_id=$2 AND `+ProposedPendingFilter+` AND content_version=$4`,
			id, s.expID, note, expectedVersion)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return s.diagnoseRevisionMiss(tx, id, expectedVersion)
		}
		ok = true
		return nil
	})
	return ok, err
}

// SetPrescreenPassNote 预审 pass 纯标注（人工全审模式）：保持 pending 不批准，
// 写 pre_review='pass'、review_note=放行理由（可空）、reviewed_version；供人工参考。
// 版本 CAS 与 SetPrescreenVerdict 同语义。
func (s *ExplorationStore) SetPrescreenPassNote(id int64, note string, expectedVersion int) (bool, error) {
	var ok bool
	err := s.withTx(func(tx *sql.Tx) error {
		res, e := tx.Exec(`UPDATE exploration_nodes
SET payload=(payload::jsonb
    || jsonb_build_object('pre_review','pass','review_note',$3::text,'reviewed_version',$4::int))::json
WHERE id=$1 AND exploration_id=$2 AND `+ProposedPendingFilter+` AND content_version=$4`,
			id, s.expID, note, expectedVersion)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return s.diagnoseRevisionMiss(tx, id, expectedVersion)
		}
		ok = true
		return nil
	})
	return ok, err
}

// diagnoseRevisionMiss 在 CAS 未命中时细分原因（§8.1.1）：不存在 / 不在待审态 / 版本冲突。
// 调用时外层已持有该行的 FOR UPDATE 锁或刚从唯一索引查到，诊断结果仅作错误分类。
func (s *ExplorationStore) diagnoseRevisionMiss(tx *sql.Tx, id int64, expectedVersion int) error {
	var state, executor, reviewStatus string
	var curVersion int
	err := tx.QueryRow(`SELECT state, COALESCE(payload->>'executor',''), COALESCE(payload->>'review_status','pending'), content_version
FROM exploration_nodes WHERE id=$1 AND exploration_id=$2`, id, s.expID).
		Scan(&state, &executor, &reviewStatus, &curVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrIntentNotFound
	}
	if err != nil {
		return err
	}
	if state != "proposed" || executor != "review" || reviewStatus != "pending" {
		return ErrNotPendingReview
	}
	if curVersion != expectedVersion {
		return ErrStaleVersion
	}
	return ErrStaleVersion // 理论上到不了：过滤器与版本都命中却没更新到
}

// reviewStatusOf 读 payload 的 review_status，缺省按 pending（兼容未迁移旧行）。
func reviewStatusOf(m map[string]any) string {
	if rs := strOf(m["review_status"]); rs != "" {
		return rs
	}
	return "pending"
}

// AddProposedIntent 落一条待审意图（state=proposed，池领不走——Frontier/ClaimIntent 只认 open）。
// 【二开·审核流 PR1】防御性补齐 review_status='pending'（调用方 createIntent 内核已写，双保险）；
// executor='review' 占位与 pending_executor 由调用方保证。
func (s *ExplorationStore) AddProposedIntent(payload map[string]any, priority int, anchors []int64, origin string) (int64, error) {
	if origin == "" {
		origin = "review"
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if payload["review_status"] == nil {
		payload["review_status"] = "pending"
	}
	return s.AddNode("intent", payload, priority, "proposed", origin, anchors)
}

// TasksWithProposed 返回"开启了审核且仍有待审意图"的任务 id → 待审数。
// 源位于 db/tasks.go 同名函数；本仓库独立成文件以保持共享文件只加不改。
func (d *DB) TasksWithProposed() (map[int64]int, error) {
	rows, err := d.Query(`SELECT t.id, COUNT(n.id) FROM tasks t
JOIN exploration_nodes n ON n.exploration_id=t.exploration_id
WHERE t.deleted_at IS NULL
  AND t.review_enabled
  AND ` + proposedPendingCols("n") + `
GROUP BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var cnt int
		if err := rows.Scan(&id, &cnt); err != nil {
			return nil, err
		}
		out[id] = cnt
	}
	return out, rows.Err()
}

// listIntentsPageFiltered 分页列意图（before 游标、states 过滤、summary ILIKE 关键词，最新在前，多取一行探 hasMore）。
func (s *ExplorationStore) listIntentsPageFiltered(states []string, before int64, limit int, q string) ([]*Node, error) {
	where := `exploration_id=$1 AND kind=$2 AND ($3 <= 0 OR id < $3)`
	args := []any{s.expID, KindIntent, before}
	if len(states) > 0 {
		ph := make([]string, 0, len(states))
		for _, st := range states {
			args = append(args, st)
			ph = append(ph, fmt.Sprintf("$%d", len(args)))
		}
		where += " AND state IN (" + strings.Join(ph, ",") + ")"
	}
	if q != "" {
		args = append(args, "%"+q+"%")
		where += fmt.Sprintf(` AND payload->>'summary' ILIKE $%d`, len(args))
	}
	args = append(args, limit+1)
	rows, err := s.db.Query(`SELECT `+nodeCols+` FROM exploration_nodes
WHERE `+where+` ORDER BY id DESC LIMIT $`+fmt.Sprintf("%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

// countIntentsFiltered 同款过滤下的意图总数（states 空=计全部 intent）。
func (s *ExplorationStore) countIntentsFiltered(states []string, q string) (int, error) {
	where := `exploration_id=$1 AND kind=$2`
	args := []any{s.expID, KindIntent}
	if len(states) > 0 {
		ph := make([]string, 0, len(states))
		for _, st := range states {
			args = append(args, st)
			ph = append(ph, fmt.Sprintf("$%d", len(args)))
		}
		where += " AND state IN (" + strings.Join(ph, ",") + ")"
	}
	if q != "" {
		args = append(args, "%"+q+"%")
		where += fmt.Sprintf(` AND payload->>'summary' ILIKE $%d`, len(args))
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM exploration_nodes WHERE `+where, args...).Scan(&n)
	return n, err
}

// ListIntentsPageWithSources 分页列本任务及直接关联任务的意图（K4 list_intents 工具的数据源）。
// 源位于 db/exploration_sources.go 同名函数；本仓库独立成文件以保持共享文件只加不改。
func (s *ExplorationStore) ListIntentsPageWithSources(states []string, before int64, limit int, q string) (nodes []*Node, hasMore bool, total int, err error) {
	if limit <= 0 {
		limit = 20
	}
	own, err := s.listIntentsPageFiltered(states, before, limit, q)
	if err != nil {
		return nil, false, 0, err
	}
	merged := own
	total, err = s.countIntentsFiltered(states, q)
	if err != nil {
		return nil, false, 0, err
	}
	sources, err := s.DirectSourceStores()
	if err != nil {
		return nil, false, 0, err
	}
	for _, source := range sources {
		page, err := source.Store.listIntentsPageFiltered(states, before, limit, q)
		if err != nil {
			return nil, false, 0, err
		}
		for _, n := range page {
			merged = append(merged, markInheritedNode(n, source.Task.TaskID))
		}
		cnt, err := source.Store.countIntentsFiltered(states, q)
		if err != nil {
			return nil, false, 0, err
		}
		total += cnt
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].ID > merged[j].ID })
	hasMore = len(merged) > limit
	if hasMore {
		merged = merged[:limit]
	}
	return merged, hasMore, total, nil
}
