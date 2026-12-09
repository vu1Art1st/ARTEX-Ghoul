package server

import (
	"fmt"
	"net/http"

	"github.com/Autumn-27/artex/db"
)

type taskLLMResolution struct {
	ProfileID *int64 `json:"profile_id,omitempty"`
	Name      string `json:"name"`
	Format    string `json:"format"`
	Model     string `json:"model"`
	Source    string `json:"source"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

func (s *Server) resolutionFromProfile(p *db.LLMProfile, source string) taskLLMResolution {
	if p == nil {
		return taskLLMResolution{Source: source, Reason: "LLM 配置不存在"}
	}
	id := p.ID
	result := taskLLMResolution{
		ProfileID: &id,
		Name:      p.Name,
		Format:    p.Format,
		Model:     p.Model,
		Source:    source,
	}
	if p.APIKey == "" {
		result.Reason = "LLM 配置未设置 API Key"
		return result
	}
	if _, _, ok := s.providerForProfile(p.ID); !ok {
		result.Reason = "LLM 配置格式或参数无效"
		return result
	}
	result.Available = true
	return result
}

// resolveTaskRoleLLM mirrors taskLLMRuntime.current without creating a provider:
// role Agent binding -> explicit task chain -> active/global environment config.
// Database failures are returned rather than represented as an unavailable model.
func (s *Server) resolveTaskRoleLLM(t *Task, agentKey string) (taskLLMResolution, error) {
	return s.resolveTaskSlotLLM(t, agentKey, "work#1")
}

// resolveTaskSlotLLM 支持 Worker 模型池的槽位解析（agentKey=="worker" 且该槽位有
// 绑定配置时，来源记为 worker_pool）。
// Ported from sharenjun/ARTEX-main@cf084b8 server/task_resolution.go（B6）。
func (s *Server) resolveTaskSlotLLM(t *Task, agentKey, workerSlot string) (taskLLMResolution, error) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return taskLLMResolution{}, fmt.Errorf("database unavailable")
	}
	a, err := s.m.pg.GetAgentByKey(agentKey)
	if err != nil {
		return taskLLMResolution{}, fmt.Errorf("load agent %q: %w", agentKey, err)
	}
	if a != nil && a.LLMProfileID != nil {
		p, err := s.m.pg.ProfileByID(*a.LLMProfileID)
		if err != nil {
			return taskLLMResolution{}, fmt.Errorf("load agent LLM profile: %w", err)
		}
		if p != nil {
			resolved := s.resolutionFromProfile(p, "agent_binding")
			if resolved.Available {
				return resolved, nil
			}
		}
	}
	state := t.llmStateSnapshot()
	if len(state.ProfileIDs) > 0 {
		if state.ActiveID == nil {
			return taskLLMResolution{Source: "task_chain", Reason: "任务 LLM 配置链额度已耗尽"}, nil
		}
		p, err := s.m.pg.ProfileByID(*state.ActiveID)
		if err != nil {
			return taskLLMResolution{}, fmt.Errorf("load task LLM profile: %w", err)
		}
		return s.resolutionFromProfile(p, "task_chain"), nil
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_resolution.go（B6）：任务未配
	// 模型链时，Worker 槽位取池内配置（缺失的槽位继续走全局兜底）。
	if agentKey == "worker" {
		ids, err := s.workerPoolProfilesForTask(t)
		if err != nil {
			return taskLLMResolution{}, fmt.Errorf("load Worker model pool: %w", err)
		}
		if id, selected := workerPoolProfileID(ids, workerSlot); selected {
			p, err := s.m.pg.ProfileByID(id)
			if err != nil {
				return taskLLMResolution{}, fmt.Errorf("load Worker pool profile: %w", err)
			}
			resolved := s.resolutionFromProfile(p, "worker_pool")
			if resolved.ProfileID == nil {
				resolved.ProfileID = &id
			}
			return resolved, nil
		}
	}
	p, err := s.m.pg.ActiveProfile()
	if err != nil {
		return taskLLMResolution{}, fmt.Errorf("load global LLM profile: %w", err)
	}
	if p != nil {
		resolved := s.resolutionFromProfile(p, "global_profile")
		if resolved.Available {
			return resolved, nil
		}
	}
	s.cfgMu.Lock()
	on, name, cfg := s.llmOn, s.llmProf, s.llmCfg
	s.cfgMu.Unlock()
	if on {
		if name == "" {
			name = "全局配置"
		}
		return taskLLMResolution{
			Name: name, Format: cfg.Provider(), Model: cfg.Model,
			Source: "environment", Available: true,
		}, nil
	}
	return taskLLMResolution{Source: "global", Reason: "没有可用的 LLM 配置"}, nil
}

func (s *Server) taskLLMResolutionHandler(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	roles := map[string]any{}
	for responseKey, agentKey := range map[string]string{
		"mainagent": "mainagent",
		"planner":   "planner",
		"worker":    "worker",
	} {
		resolved, err := s.resolveTaskRoleLLM(t, agentKey)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		roles[responseKey] = resolved
	}
	// Ported from sharenjun/ARTEX-main@cf084b8 server/task_resolution.go（B6）：逐槽位
	// 回显（前端按 work#1…work#N 展示各自实际生效的模型）。
	workerCount := s.workerSlotsForTask(t)
	slots := make(map[string]taskLLMResolution, workerCount)
	for slot := 1; slot <= workerCount; slot++ {
		name := fmt.Sprintf("work#%d", slot)
		resolved, err := s.resolveTaskSlotLLM(t, "worker", name)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		slots[name] = resolved
	}
	roles["worker_slots"] = slots
	writeJSON(w, http.StatusOK, roles)
}
