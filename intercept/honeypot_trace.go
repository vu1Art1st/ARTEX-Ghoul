// B12（0.1.8 新特性重写，无源码）：工具调用链回溯（文章 intercept/trace.go + agent/capture.go 的链状态语义）。
// 四态：not_started / succeeded / failed / unknown（解析不完整或只有调用没有结果）。
package intercept

import (
	"strings"

	"github.com/Autumn-27/artex/db"
)

// ToolChainStatus 根据上下文里的历史工具调用判定指定调用的链状态。
// entries 通常是 review context 里已记录的 tool_use/tool_result 条目（按时间顺序）。
func ToolChainStatus(entries []db.InterceptContextEntry, toolName, toolUseID string) string {
	foundUse := false
	foundResult := false
	failed := false
	unknown := false
	for _, e := range entries {
		if toolUseID != "" && e.ToolUseID != "" && e.ToolUseID != toolUseID {
			continue
		}
		if e.Tool != "" && toolName != "" && !strings.EqualFold(e.Tool, toolName) {
			continue
		}
		if e.Truncated {
			unknown = true
		}
		switch strings.ToLower(e.Kind) {
		case "tool_use", "tool_call":
			foundUse = true
		case "tool_result", "tool_output", "result":
			foundResult = true
			if e.IsError {
				failed = true
			}
		}
	}
	switch {
	case !foundUse && !foundResult:
		return "not_started"
	case unknown:
		return "unknown"
	case foundUse && !foundResult:
		return "unknown"
	case failed:
		return "failed"
	case foundResult:
		return "succeeded"
	}
	return "unknown"
}

// PriorToolChainStatus 汇总上下文历史里对同一工具的最近一次已完成调用状态：
// 有 tool_use+tool_result 配对 → 按成功/失败；仅有未完成调用 → unknown；没有任何记录 → not_started。
func PriorToolChainStatus(entries []db.InterceptContextEntry, toolName string) string {
	results := map[string]db.InterceptContextEntry{}
	for _, e := range entries {
		switch strings.ToLower(e.Kind) {
		case "tool_result", "tool_output", "result":
			results[e.ToolUseID] = e
		}
	}
	status := "not_started"
	pending := false
	for _, e := range entries {
		if e.Tool != "" && toolName != "" && !strings.EqualFold(e.Tool, toolName) {
			continue
		}
		switch strings.ToLower(e.Kind) {
		case "tool_use", "tool_call":
			if res, ok := results[e.ToolUseID]; ok {
				status = ToolChainStatus([]db.InterceptContextEntry{e, res}, toolName, e.ToolUseID)
			} else {
				pending = true
			}
		}
	}
	if status == "not_started" && pending {
		return "unknown"
	}
	return status
}
