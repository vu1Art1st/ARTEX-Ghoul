// Ported from sharenjun/ARTEX-main@cf084b8 agent/worker_resume.go（B5）：Worker 会话恢复
// 分类（fresh/restored/degraded/unknown）。把"历史缺失"和"历史损坏"分开：一个未收到
// tool_result 的 tool_use 可能已经产生了外部副作用，丢弃它等于无法证明它没跑过。
//
// 偏差（明写）：源侧用 norma/llm 的 HistoryError（属 B8 的推理历史回放）；本仓库 B8 未落地，
// 这里用本地等价类型 workerHistoryError 承载同样的 Reason/Cause/ToolID 三元信息。
package agent

import (
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

// workerHistoryError 对应源侧 llm.HistoryError（B8 落地后可直接换成该类型）。
type workerHistoryError struct {
	Reason string
	ToolID string
	Cause  error
}

func (e *workerHistoryError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Reason, e.Cause)
	}
	return e.Reason
}

func (e *workerHistoryError) Unwrap() error { return e.Cause }

// resumeWorkerConversation 区分「历史缺失」与「历史损坏」。
func resumeWorkerConversation(session *agentcore.Session, store *transcript.Store, sessionID string) (string, error) {
	records, err := store.Load(store.MainPath(sessionID))
	if err != nil {
		return "degraded", &workerHistoryError{Reason: "worker transcript cannot be read or is corrupt", Cause: err}
	}
	if len(records) == 0 {
		return "fresh", nil
	}
	if toolID := pendingTranscriptTool(records); toolID != "" {
		return "unknown", &workerHistoryError{Reason: "worker tool execution result is unknown; inspect persisted results before retrying", ToolID: toolID}
	}
	if err = session.Resume(sessionID); err != nil {
		return "degraded", &workerHistoryError{Reason: "worker conversation resume failed", Cause: err}
	}
	if len(session.Messages()) == 0 {
		return "degraded", &workerHistoryError{Reason: "worker transcript contains no usable conversation"}
	}
	return "restored", nil
}

// pendingTranscriptTool：关联按记录顺序消费。早先结果之后被复用的 ID 是独立调用，
// 出错的 tool_result 同样算已结算该次调用。
func pendingTranscriptTool(records []transcript.Record) string {
	pending := map[string]int{}
	var order []string
	for _, record := range records {
		if record.Message == nil {
			continue
		}
		for _, block := range record.Message.Content {
			switch block.Type {
			case llm.BlockToolUse:
				if block.ID != "" {
					pending[block.ID]++
					order = append(order, block.ID)
				}
			case llm.BlockToolResult:
				if pending[block.ToolUseID] > 0 {
					pending[block.ToolUseID]--
				}
			}
		}
	}
	for _, id := range order {
		if pending[id] > 0 {
			return id
		}
	}
	return ""
}

func emitWorkerRecovery(emit func(db.Activity), state string, err error) {
	if emit == nil {
		return
	}
	labels := map[string]string{"restored": "已恢复已保存会话", "degraded": "恢复降级，需核对", "unknown": "上次动作结果未知，需核对", "write_failed": "会话写盘失败，后续恢复可能不完整"}
	summary := "Worker " + labels[state]
	detail := summary
	if err != nil {
		detail += fmt.Sprintf("：%v", err)
	}
	if state != "restored" {
		detail += "。已保存事实、检查点、工具结果和人工消息保留；动作可能已发生但结果未保存时不能当作尚未执行，不根据 Planner 交接盲目重放。"
	}
	metadata, _ := json.Marshal(map[string]any{"worker_recovery": map[string]string{"state": state, "guidance": "verify_saved_results_before_retry"}})
	emit(db.Activity{Kind: "recovery", Summary: summary, Detail: detail, IsError: err != nil, Metadata: metadata})
}

// priorWorkerExecution：新排队的人工回合在首次 Worker 执行前就已记录，它不构成
// 副作用发生过的证据，因此不能拦住它的首次执行。
func priorWorkerExecution(activities []db.Activity) bool {
	for _, activity := range activities {
		if activity.Kind != "user" && activity.Kind != "recovery" {
			return true
		}
	}
	return false
}
