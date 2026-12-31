// Ported from BaaRai/ARTEX@95c5cea agent/coverage_frontier.go
package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/sandbox"
)

const (
	coverageFrontierField       = "coverage_frontier"
	plannerFrontierTopUncovered = 10
	plannerFrontierGatePreview  = 5
	workerFrontierTopUncovered  = 25

	untestedFrontierTopCells = 10
	untestedFrontierNote     = "目标达成仅表示找到一条通路，不代表覆盖完整"
)

// factStateKey 计算确定性探索状态键：
// sha256(endpoint|method|actor_role|auth_state|preconditions_hash|parameter_class)。
// 只用于索引/去重提示，不用于自动删除或合并不同文本结论。
func factStateKey(endpoint, method, actorRole, authState string, prerequisites []string, filterState, parameterClass string) string {
	endpoint = strings.TrimSpace(endpoint)
	method = strings.ToUpper(strings.TrimSpace(method))
	actorRole = strings.ToLower(strings.TrimSpace(actorRole))
	authState = strings.ToLower(strings.TrimSpace(authState))
	parameterClass = strings.TrimSpace(parameterClass)
	filterState = strings.TrimSpace(filterState)

	preconditionsHash := ""
	pre := make([]string, 0, len(prerequisites))
	for _, p := range prerequisites {
		if v := strings.TrimSpace(p); v != "" {
			pre = append(pre, v)
		}
	}
	if len(pre) > 0 || filterState != "" {
		sort.Strings(pre)
		sum := sha256.Sum256([]byte(strings.Join(pre, "\n") + "|" + filterState))
		preconditionsHash = hex.EncodeToString(sum[:])
	}
	key := sha256.Sum256([]byte(strings.Join([]string{
		endpoint, method, actorRole, authState, preconditionsHash, parameterClass,
	}, "|")))
	return hex.EncodeToString(key[:])
}

func factMapValue(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func factStringSliceValue(v any) []string {
	switch v := v.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// applyFactStateKey 为 Fact payload 写入 state_key（G3.2）。payload 已经过
// G3.1 条件化时复用其中的 actor/conditions；否则从输入重新归一化。
func applyFactStateKey(payload map[string]any, it factItem) {
	actor := factMapValue(payload["actor"])
	if actor == nil {
		actor = normalizeFactActor(it.Actor)
	}
	cond := factMapValue(payload["conditions"])
	if cond == nil {
		cond = normalizeFactConditions(it.Conditions)
	}
	parameterClass := strings.TrimSpace(it.ParameterClass)
	if parameterClass == "" {
		parameterClass = factMapString(cond, "parameter_class")
	}
	payload["state_key"] = factStateKey(
		factMapString(cond, "endpoint"),
		factMapString(cond, "method"),
		factMapString(actor, "role"),
		factMapString(actor, "auth_state"),
		factStringSliceValue(cond["prerequisites"]),
		factMapString(cond, "filter_state"),
		parameterClass,
	)
}

func factActorRolesFromNodes(nodes []*db.Node) []string {
	seen := map[string]bool{}
	var roles []string
	for _, n := range nodes {
		if n == nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			continue
		}
		actor := factMapValue(p["actor"])
		role := strings.TrimSpace(factMapString(actor, "role"))
		if role == "" {
			continue
		}
		if !seen[role] {
			seen[role] = true
			roles = append(roles, role)
		}
	}
	sort.Strings(roles)
	return roles
}

// buildUntestedFrontierSummary 从只读 CoverageMatrix 生成 Goal 模式的未测前沿
// 精简视图。它不写入 DB、不修改矩阵计数，也不因目标达成而把分支标为已覆盖。
func buildUntestedFrontierSummary(matrix *CoverageMatrix, actors []string, topN int) map[string]any {
	if matrix == nil {
		return nil
	}
	if topN <= 0 {
		topN = untestedFrontierTopCells
	}
	if len(actors) == 0 {
		actors = []string{"unspecified"}
	}
	dimCounts := map[string]int{}
	dims := make([]map[string]any, 0, len(matrix.ByDimension))
	for _, d := range matrix.ByDimension {
		if d.Total == 0 {
			continue
		}
		dimCounts[d.Dimension] = d.Untested
		dims = append(dims, map[string]any{
			"dimension": d.Dimension,
			"label":     d.Label,
			"total":     d.Total,
			"untested":  d.Untested,
			"open":      d.Open,
			"running":   d.Running,
			"done":      d.Done,
		})
	}
	type gapView struct {
		assetType string
		dimension string
		label     string
		untested  int
		samples   []string
	}
	gaps := make([]gapView, 0, len(matrix.TopGaps))
	for _, g := range matrix.TopGaps {
		if g.Untested <= 0 {
			continue
		}
		gaps = append(gaps, gapView{
			assetType: g.AssetType, dimension: g.Dimension, label: g.Label,
			untested: g.Untested, samples: g.Samples,
		})
	}
	if len(gaps) == 0 && len(matrix.Cells) > 0 {
		cells := append([]CoverageCell(nil), matrix.Cells...)
		sort.SliceStable(cells, func(i, j int) bool {
			if cells[i].Untested != cells[j].Untested {
				return cells[i].Untested > cells[j].Untested
			}
			if cells[i].Dimension != cells[j].Dimension {
				return cells[i].Dimension < cells[j].Dimension
			}
			return cells[i].AssetType < cells[j].AssetType
		})
		for _, c := range cells {
			if c.Untested <= 0 {
				continue
			}
			gaps = append(gaps, gapView{
				assetType: c.AssetType, dimension: c.Dimension,
				label: DimensionLabel(c.Dimension), untested: c.Untested,
			})
		}
	}

	totalCandidates := len(gaps) * len(actors)
	top := make([]map[string]any, 0, topN)
	for _, actor := range actors {
		for _, g := range gaps {
			if len(top) >= topN {
				break
			}
			cell := map[string]any{
				"asset_type": g.assetType,
				"dimension":  g.dimension,
				"label":      g.label,
				"untested":   g.untested,
				"actor":      actor,
			}
			if len(g.samples) > 0 {
				cell["samples"] = g.samples
			}
			top = append(top, cell)
		}
		if len(top) >= topN {
			break
		}
	}
	summary := map[string]any{
		"note":                      untestedFrontierNote,
		"task_mode":                 db.TaskModeGoal,
		"source":                    "coverage_matrix",
		"assets":                    matrix.Assets,
		"tested_assets":             matrix.Tested,
		"untested_assets":           matrix.UntestedAssets,
		"untested_dimension_counts": dimCounts,
		"dimensions":                dims,
		"actors":                    actors,
		"top_limit":                 topN,
		"top_cells":                 top,
		"truncated":                 totalCandidates > len(top),
		"untested_candidate_cells":  totalCandidates,
	}
	return summary
}

// goalUntestedFrontierSummary 在 Goal 模式、EXPLORATION_FRONTIER_GOAL 开启且
// 覆盖矩阵可用时返回未测前沿摘要；其他情况返回 nil（不增加上下文开销）。
func (t *ToolSet) goalUntestedFrontierSummary(factNodes []*db.Node) map[string]any {
	if t == nil || t.as == nil || t.ts == nil || t.taskID <= 0 || t.coverageDisabled {
		return nil
	}
	mode, _, _, err := t.as.TaskCoverageConfig(t.taskID)
	if err != nil || mode != db.TaskModeGoal {
		return nil
	}
	matrix := t.coverageMatrix()
	if matrix == nil || matrix.Assets == 0 {
		return nil
	}
	actors := factActorRolesFromNodes(factNodes)
	// G3.2 遗留风险收口：actor 维度同时对齐任务存储的测试账号（task_credentials），
	// 与结构 Fact 里的 actor.role 合并去重；anon 与 anonymous 归一，绝不读取密码。
	if t.as != nil {
		seen := make(map[string]bool, len(actors)+1)
		for _, a := range actors {
			seen[strings.ToLower(a)] = true
		}
		for _, raw := range t.as.TaskFrontierActors(t.taskID) {
			a := strings.TrimSpace(raw)
			if a == "" {
				continue
			}
			if strings.EqualFold(a, "anon") {
				a = "anonymous"
			}
			key := strings.ToLower(a)
			if seen[key] {
				continue
			}
			seen[key] = true
			actors = append(actors, a)
		}
		sort.Strings(actors)
	}
	return buildUntestedFrontierSummary(matrix, actors, untestedFrontierTopCells)
}

func (t *ToolSet) loadCoverageFrontier(topN int) (*db.CoverageFrontierReport, error) {
	if t.frontierSummaryFn != nil {
		return t.frontierSummaryFn(t.taskID)
	}
	if t.as == nil || t.taskID <= 0 {
		return nil, nil
	}
	_, _, _ = t.as.RefreshFrontierFromTaskAssets(t.taskID)
	return t.as.CoverageFrontierSummary(t.taskID, topN)
}

func (t *ToolSet) loadWorkerCoverageFrontier(topN int) (*db.CoverageFrontierReport, error) {
	if t.frontierSummaryFn != nil {
		return t.frontierSummaryFn(t.taskID)
	}
	if t.as == nil || t.taskID <= 0 {
		return nil, nil
	}
	return t.as.CoverageFrontierSummary(t.taskID, topN)
}

// workerCoverageFrontierBlock returns a concise, bounded, untrusted-data-framed
// block of the task's seeded open frontier cells for a worker prompt in coverage
// mode. In goal mode, when coverage is disabled, or when no open frontier cells
// exist, it returns "" so non-coverage tasks incur zero prompt overhead.
func (t *ToolSet) workerCoverageFrontierBlock(env dataEnvelope) string {
	if t.coverageDisabled {
		return ""
	}
	rep, err := t.loadWorkerCoverageFrontier(workerFrontierTopUncovered)
	if err != nil || rep == nil || rep.TaskMode != db.TaskModeCoverage || len(rep.TopUncovered) == 0 {
		return ""
	}
	return renderWorkerCoverageFrontier(rep, env)
}

func renderWorkerCoverageFrontier(rep *db.CoverageFrontierReport, env dataEnvelope) string {
	if rep == nil || rep.TaskMode != db.TaskModeCoverage || len(rep.TopUncovered) == 0 {
		return ""
	}
	lines := make([]string, 0, len(rep.TopUncovered))
	for _, c := range rep.TopUncovered {
		parts := []string{
			"surface=" + c.Surface,
			"risk_area=" + c.RiskArea,
		}
		if c.Vector != "" {
			parts = append(parts, "vector="+c.Vector)
		}
		if c.Actor != "" {
			parts = append(parts, "actor="+c.Actor)
		}
		line := "- " + strings.Join(parts, " | ")
		if c.RequiresDevice {
			line += " [device]"
		}
		lines = append(lines, line)
	}
	var b strings.Builder
	if rep.DeviceOpenCount > 0 {
		fmt.Fprintf(&b, "\n\n[Seeded open coverage frontier cells (reference for record_coverage; static open %d, device %d / total %d)]:\n",
			rep.StaticOpenCount, rep.DeviceOpenCount, rep.TotalCount)
	} else {
		fmt.Fprintf(&b, "\n\n[Seeded open coverage frontier cells (reference for record_coverage; open %d / total %d)]:\n",
			rep.OpenCount, rep.TotalCount)
	}
	b.WriteString("Stay on your assigned intent. When calling record_coverage for any cell below, reuse its exact seeded surface, risk_area, vector, and actor verbatim instead of inventing custom variants. Cells marked [device] require runtime device/emulator evidence.\n")
	b.WriteString(env.wrap(coverageFrontierField, strings.Join(lines, "\n")))
	if rem := rep.OpenCount - len(rep.TopUncovered); rem > 0 {
		fmt.Fprintf(&b, "\n- and %d more open frontier cells", rem)
	}
	return b.String()
}

// coverageFrontierBlock returns the planner's Active-SLAM frontier block when
// the task is in coverage mode. In goal mode it returns "".
func (t *ToolSet) coverageFrontierBlock(wrapup bool, env dataEnvelope) string {
	if t.coverageDisabled {
		return ""
	}
	limit := plannerFrontierTopUncovered
	if wrapup {
		limit = plannerWrapupMaxGaps
	}
	rep, err := t.loadCoverageFrontier(limit)
	if err != nil || rep == nil || rep.TaskMode != db.TaskModeCoverage {
		return ""
	}
	return renderCoverageFrontier(rep, wrapup, env)
}

func renderCoverageFrontier(rep *db.CoverageFrontierReport, wrapup bool, env dataEnvelope) string {
	return renderCoverageFrontierForDevice(rep, wrapup, env, sandbox.ADBDeviceConfigured())
}

func renderCoverageFrontierForDevice(rep *db.CoverageFrontierReport, wrapup bool, env dataEnvelope, hasDevice bool) string {
	if rep == nil || rep.TaskMode != db.TaskModeCoverage {
		return ""
	}
	var stateParts []string
	for _, st := range []string{
		db.FrontierStateUntested,
		db.FrontierStateRunning,
		db.FrontierStateVerifiedClean,
		db.FrontierStateVulnerable,
		db.FrontierStateOutOfScope,
		db.FrontierStateWaived,
	} {
		if n := rep.CountsByState[st]; n > 0 {
			stateParts = append(stateParts, fmt.Sprintf("%s %d", st, n))
		}
	}
	stateSummary := "empty"
	if len(stateParts) > 0 {
		stateSummary = strings.Join(stateParts, ", ")
	}
	var b strings.Builder
	if wrapup {
		if rep.DeviceOpenCount > 0 && hasDevice {
			fmt.Fprintf(&b, "\n\n[Coverage frontier (coverage mode, wrap-up): open %d (static %d, device %d) / total %d (%s).]\n", rep.OpenCount, rep.StaticOpenCount, rep.DeviceOpenCount, rep.TotalCount, stateSummary)
		} else if rep.DeviceOpenCount > 0 {
			fmt.Fprintf(&b, "\n\n[Coverage frontier (coverage mode, wrap-up): static open %d (device %d) / total %d (%s).]\n", rep.StaticOpenCount, rep.DeviceOpenCount, rep.TotalCount, stateSummary)
		} else {
			fmt.Fprintf(&b, "\n\n[Coverage frontier (coverage mode, wrap-up): %d uncovered blind spot(s) remaining out of %d total (%s).]\n", rep.OpenCount, rep.TotalCount, stateSummary)
		}
	} else {
		if rep.DeviceOpenCount > 0 && hasDevice {
			fmt.Fprintf(&b, "\n\n[Coverage frontier (coverage mode): open %d (static %d, device %d) / total %d (%s); task completion requires 0 uncovered cells (ADB device configured) or operator waiver]", rep.OpenCount, rep.StaticOpenCount, rep.DeviceOpenCount, rep.TotalCount, stateSummary)
		} else if rep.DeviceOpenCount > 0 {
			fmt.Fprintf(&b, "\n\n[Coverage frontier (coverage mode): static open %d (device %d) / total %d (%s); static-phase completion requires 0 static open cells or operator waiver]", rep.StaticOpenCount, rep.DeviceOpenCount, rep.TotalCount, stateSummary)
		} else {
			fmt.Fprintf(&b, "\n\n[Coverage frontier (coverage mode): open %d / total %d (%s); task completion requires 0 uncovered cells or operator waiver]", rep.OpenCount, rep.TotalCount, stateSummary)
		}
		if len(rep.RiskClasses) > 0 {
			fmt.Fprintf(&b, " risk_classes=[%s]", strings.Join(rep.RiskClasses, ", "))
		}
	}
	if rep.DeviceOpenCount > 0 {
		if hasDevice {
			fmt.Fprintf(&b, "\n%d open cell(s) require a device and count toward task completion because an ADB device is configured; if the device is unavailable, have an operator waive them.", rep.DeviceOpenCount)
		} else {
			fmt.Fprintf(&b, "\n%d open cell(s) require a device and do not count toward the static-phase completion stop.", rep.DeviceOpenCount)
		}
	}
	if rep.CandidatesOmitted {
		fmt.Fprintf(&b, "\n(candidate enumeration stopped at the %d-cell cap; scope-declared candidates beyond the cap are not represented)", db.MaxFrontierCellsPerTask)
	}
	if len(rep.TopUncovered) == 0 {
		return b.String()
	}
	lines := make([]string, 0, len(rep.TopUncovered))
	for _, c := range rep.TopUncovered {
		lines = append(lines, "- "+c.String())
	}
	b.WriteString("\nTop uncovered blind spots (dispatch intents targeting these and record outcomes via record_coverage):\n")
	b.WriteString(env.wrap(coverageFrontierField, strings.Join(lines, "\n")))
	if rem := rep.OpenCount - len(rep.TopUncovered); rem > 0 {
		fmt.Fprintf(&b, "\n- and %d more uncovered cells", rem)
	}
	return b.String()
}

// coverageFrontierBlocker returns a non-empty refusal message when the task is
// in coverage mode and still has uncovered frontier cells. In goal mode (or
// when 0 open cells remain), it returns "".
func (t *ToolSet) coverageFrontierBlocker() (string, error) {
	rep, err := t.loadCoverageFrontier(plannerFrontierGatePreview)
	if err != nil {
		return "", err
	}
	if rep == nil || rep.TaskMode != db.TaskModeCoverage {
		return "", nil
	}
	hasDevice := sandbox.ADBDeviceConfigured()
	blocking := rep.BlockingOpenCountForDevice(hasDevice)
	if blocking == 0 {
		if rep.CandidatesOmitted {
			return "coverage mode candidate enumeration was capped; candidates beyond the cap are not represented, so completion cannot be claimed from the open count alone", nil
		}
		return "", nil
	}
	preview := make([]string, 0, len(rep.TopUncovered))
	for _, c := range rep.TopUncovered {
		if c.RequiresDevice && !hasDevice {
			continue
		}
		preview = append(preview, c.String())
	}
	if len(preview) == 0 {
		return fmt.Sprintf("coverage mode requires 0 uncovered frontier cells (%d remaining); cover them via record_coverage or have an operator waive them", blocking), nil
	}
	detail := strings.Join(preview, "; ")
	if rem := blocking - len(preview); rem > 0 {
		detail += fmt.Sprintf(" (+%d more)", rem)
	}
	return fmt.Sprintf("coverage mode requires 0 uncovered frontier cells (%d remaining: %s); cover them via record_coverage or have an operator waive them", blocking, detail), nil
}

// coverageFrontierOpen returns the number of uncovered frontier cells of a
// coverage-mode task, and 0 in goal mode.
func (t *ToolSet) coverageFrontierOpen() (int, error) {
	rep, err := t.loadCoverageFrontier(1)
	if err != nil || rep == nil || rep.TaskMode != db.TaskModeCoverage {
		return 0, err
	}
	return rep.BlockingOpenCountForDevice(sandbox.ADBDeviceConfigured()), nil
}

// coverageFrontierCandidatesOmitted reports whether a coverage-mode
// ingestion stopped enumerating candidates at the cap, so stored rows do not
// cover the whole candidate set.
func (t *ToolSet) coverageFrontierCandidatesOmitted() (bool, error) {
	rep, err := t.loadCoverageFrontier(1)
	if err != nil || rep == nil || rep.TaskMode != db.TaskModeCoverage {
		return false, err
	}
	return rep.CandidatesOmitted, nil
}
