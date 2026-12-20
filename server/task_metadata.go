package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
)

const (
	maxTaskNameRunes           = 200
	maxTaskMetadataRequestSize = 16 << 10
)

// updateTaskMetadata changes list-only task metadata. It intentionally does not
// touch lifecycle state, scheduling, or the task's immutable description/goal.
func (s *Server) updateTaskMetadata(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("id")
	if _, ok := s.m.Task(taskID); !ok {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTaskMetadataRequestSize)
	var request struct {
		Name        *string `json:"name"`
		Pinned      *bool   `json:"pinned"`
		WorkerCount *int    `json:"worker_count"` // P8：0=跟随全局，1..50=任务级并发
		// Ported from IcebergN2026/artex-ld@f89a374 server/server.go（B1 审核闸门）
		ReviewAuto    *bool `json:"review_auto"`
		ReviewEnabled *bool `json:"review_enabled"`
	}
	if err := decode(r, &request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "请求正文过大")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	if request.Name == nil && request.Pinned == nil && request.WorkerCount == nil &&
		request.ReviewAuto == nil && request.ReviewEnabled == nil {
		writeErr(w, http.StatusBadRequest, "至少需要提供 name、pinned、worker_count、review_auto 或 review_enabled")
		return
	}
	if request.WorkerCount != nil && (*request.WorkerCount < 0 || *request.WorkerCount > db.MaxTaskWorkerCount) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("worker_count 必须在 0 到 %d 之间", db.MaxTaskWorkerCount))
		return
	}
	if request.Name != nil {
		name := strings.TrimSpace(*request.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "任务名称不能为空")
			return
		}
		if utf8.RuneCountInString(name) > maxTaskNameRunes {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("任务名称最多 %d 个字符", maxTaskNameRunes))
			return
		}
		request.Name = &name
	}
	task, err := s.m.UpdateTaskMetadata(taskID, db.TaskPatch{Name: request.Name, Pinned: request.Pinned, WorkerCount: request.WorkerCount,
		ReviewAuto: request.ReviewAuto, ReviewEnabled: request.ReviewEnabled})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if task == nil {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	dto := taskDTO(task, s.resolvedTaskStatus(task))
	if request.WorkerCount != nil {
		// 立即生效：增容补槽位、缩容等当前意图跑完。
		s.engine.ReconcileWorkers(task)
	}
	dto.WorkerActualCount, dto.WorkerTargetCount = s.engine.WorkerCounts(task)
	writeJSON(w, http.StatusOK, dto)
}
