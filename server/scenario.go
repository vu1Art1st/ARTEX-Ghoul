// B13（0.1.8 新特性重写，无源码）：场景独立组件的 API 与提示词/工具过滤接入。
package server

import (
	"net/http"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// scenarioComponentCatalog 返回可用的场景组件声明（前端分组/排序/编辑用）。
func (s *Server) scenarioComponentCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"components": db.ScenarioComponentCatalog()})
}

// updateTaskCategoryScenarioComponents 保存任务类别的组件列表。
// 请求：{"keys":["web_fingerprint", ...]}；空数组表示未配置（旧提示词/工具集不变）。
func (s *Server) updateTaskCategoryScenarioComponents(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad task category id")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTaskCategoryRequestBytes)
	var req struct {
		Keys []string `json:"keys"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	norm, err := db.NormalizeScenarioComponentKeys(req.Keys)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := pg.SetTaskCategoryScenarioComponents(id, norm); err != nil {
		writeTaskCategoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"category_id": id, "scenario_components": norm})
}

// scenarioPromptSuffix 返回某任务类别下指定角色的场景组件提示词后缀（无配置/无匹配返回空串）。
func scenarioPromptSuffix(pg *db.DB, categoryName, role string) string {
	if pg == nil {
		return ""
	}
	keys, err := pg.GetTaskCategoryScenarioComponentsByName(categoryName)
	if err != nil || len(keys) == 0 {
		return ""
	}
	text := db.ScenarioComponentsPrompt(keys, role)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return "\n\n" + text
}
