// Ported from sharenjun/ARTEX-main@cf084b8 db/finding_cases.go（归并判断融合 B9）：
// 疑似重复建议池、建议裁决（否决→写 finding_case_blocks 形成永久否定记忆），
// 以及按「实际缺陷」而非「上报记录」统计的独立漏洞口径。
//
// 说明：finding_case_suggestions / finding_case_blocks 两表本仓库早已存在
// （db/schema.sql），但此前没有任何读写路径——本文件把它们接上，因此零迁移。
package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// FindingCaseSuggestion 是被人工审核前的一条疑似重复建议；state 为 pending/rejected。
type FindingCaseSuggestion struct {
	ID      int64  `json:"id,string"`
	TaskID  int64  `json:"task_id,string"`
	LeftID  int64  `json:"left_id,string"`
	RightID int64  `json:"right_id,string"`
	Title   string `json:"title"`
	Reason  string `json:"reason"`
	State   string `json:"state"`
}

// SuggestFindingCase 登记一条「疑似同一漏洞」建议。它不是自动合并：只有人工接受
// 才会真正归并；被否决后会写入 finding_case_blocks，之后同一条建议不再被接受。
func (d *DB) SuggestFindingCase(ctx context.Context, taskID, left, right int64, title, reason string) (int64, error) {
	if strings.TrimSpace(title) == "" || strings.TrimSpace(reason) == "" {
		return 0, errors.New("建议需要名称和具体证据理由")
	}
	ids, err := sortedFindingIDs([]int64{left, right})
	if err != nil {
		return 0, err
	}
	var id int64
	err = d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		if err := lockFindingCaseTask(tx, taskID); err != nil {
			return err
		}
		for _, fid := range ids {
			var tid sql.NullInt64
			if err := tx.QueryRow(`SELECT task_id FROM findings WHERE id=$1`, fid).Scan(&tid); err != nil {
				return err
			}
			if !tid.Valid || tid.Int64 != taskID {
				return errors.New("只能建议同一任务的归并")
			}
		}
		var blocked bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_case_blocks WHERE left_id=$1 AND right_id=$2)`, ids[0], ids[1]).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return errors.New("人工已否决该归并")
		}
		return tx.QueryRow(`INSERT INTO finding_case_suggestions(task_id,left_id,right_id,title,reason) VALUES($1,$2,$3,$4,$5) ON CONFLICT(left_id,right_id) DO UPDATE SET reason=EXCLUDED.reason WHERE finding_case_suggestions.state='pending' RETURNING id`, taskID, ids[0], ids[1], title, reason).Scan(&id)
	})
	return id, err
}

// FindingCaseSuggestions 返回待审核建议（taskID=0 表示全部任务）。
func (d *DB) FindingCaseSuggestions(taskID int64) ([]FindingCaseSuggestion, error) {
	rows, err := d.Query(`SELECT id,task_id,left_id,right_id,title,reason,state FROM finding_case_suggestions WHERE state='pending' AND ($1::bigint=0 OR task_id=$1) ORDER BY id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FindingCaseSuggestion{}
	for rows.Next() {
		var s FindingCaseSuggestion
		if err := rows.Scan(&s.ID, &s.TaskID, &s.LeftID, &s.RightID, &s.Title, &s.Reason, &s.State); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ResolveFindingCaseSuggestion 接受或否决一条建议。接受走与人工归并完全相同的
// 路径（MergeFindingCase）；否决写入否定记忆，后续 SuggestFindingCase 会直接拒绝。
func (d *DB) ResolveFindingCaseSuggestion(ctx context.Context, id int64, accept bool) (int64, error) {
	var s FindingCaseSuggestion
	if err := d.QueryRow(`SELECT task_id,left_id,right_id,title,reason,state FROM finding_case_suggestions WHERE id=$1`, id).Scan(&s.TaskID, &s.LeftID, &s.RightID, &s.Title, &s.Reason, &s.State); err != nil {
		return 0, err
	}
	if s.State != "pending" {
		return 0, ErrFindingCaseConflict
	}
	if accept {
		return d.MergeFindingCase(ctx, s.TaskID, []int64{s.LeftID, s.RightID}, s.Title, s.Reason, "human")
	}
	return 0, d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		if err := lockFindingCaseTask(tx, s.TaskID); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE finding_case_suggestions SET state='rejected' WHERE id=$1 AND state='pending'`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrFindingCaseConflict
		}
		if _, err := tx.Exec(`INSERT INTO finding_case_blocks(left_id,right_id,reason) VALUES($1,$2,'人工否决') ON CONFLICT DO NOTHING`, s.LeftID, s.RightID); err != nil {
			return err
		}
		return nil
	})
}

// FindingDistinctStats 按「实际缺陷」计数：未归并的上报各算一条，已归并的一组算一条。
// severity 为空表示尚未评估，单独计数，避免把「待评估」混进等级分布。
type FindingDistinctStats struct {
	Total      int `json:"total"`
	Reports    int `json:"reports"`
	Critical   int `json:"critical"`
	High       int `json:"high"`
	Medium     int `json:"medium"`
	Low        int `json:"low"`
	Unassessed int `json:"unassessed"`
}

func (d *DB) DistinctFindingStats(taskID string) (*FindingDistinctStats, error) {
	filter := FindingFilter{TaskID: taskID}
	where, args := filter.where()
	s := new(FindingDistinctStats)
	err := d.QueryRow(`WITH observations AS (SELECT f.id,f.severity,COALESCE(m.case_id,0) cid FROM findings f LEFT JOIN tasks t ON t.id=f.task_id LEFT JOIN finding_case_members m ON m.finding_id=f.id`+where+`), defects AS (SELECT severity FROM observations WHERE cid=0 UNION ALL SELECT c.severity FROM finding_cases c WHERE c.id IN(SELECT cid FROM observations WHERE cid>0)) SELECT count(*),(SELECT count(*) FROM observations),count(*) FILTER(WHERE severity='critical'),count(*) FILTER(WHERE severity='high'),count(*) FILTER(WHERE severity='medium'),count(*) FILTER(WHERE severity='low'),count(*) FILTER(WHERE severity='') FROM defects`, args...).Scan(&s.Total, &s.Reports, &s.Critical, &s.High, &s.Medium, &s.Low, &s.Unassessed)
	return s, err
}
