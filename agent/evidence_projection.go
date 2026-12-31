// G4.5：Planner 态势中的证据状态投影——明确区分 goal_proven（CommitGoalProof
// 绑定当前验证快照）与 reported_unverified（仅 Worker 文本/未过验证门的 addFinding）。
package agent

import (
	"context"
	"sort"

	"github.com/Autumn-27/artex/db"
)

const evidenceProjectionNote = "goal_proven=已通过 CommitGoalProof 绑定验证快照；reported_unverified=仅有 Worker 文本汇报或未通过验证门的 Finding，不能作为目标已证实达成的依据。"

func (t *ToolSet) goalProofProjection(goals []*db.Node) (map[int64]string, map[string]any) {
	statuses := map[int64]string{}
	proven := make([]int64, 0)
	unverified := make([]int64, 0)
	for _, g := range goals {
		if g == nil || g.Kind != db.KindGoal || g.State != "met" {
			continue
		}
		current := false
		if t != nil && t.ts != nil {
			if ok, err := t.ts.GoalProofCurrent(context.Background(), g.ID); err == nil {
				current = ok
			}
		}
		if current {
			statuses[g.ID] = "goal_proven"
			proven = append(proven, g.ID)
		} else {
			statuses[g.ID] = "reported_unverified"
			unverified = append(unverified, g.ID)
		}
	}
	sort.Slice(proven, func(i, j int) bool { return proven[i] < proven[j] })
	sort.Slice(unverified, func(i, j int) bool { return unverified[i] < unverified[j] })
	return statuses, map[string]any{
		"goal_proven":         proven,
		"reported_unverified": unverified,
		"note":                evidenceProjectionNote,
	}
}

func (t *ToolSet) findingProofProjection(findings []*db.Node) (map[int64]db.FindingProofInfo, map[string]any) {
	infos := map[int64]db.FindingProofInfo{}
	ids := make([]int64, 0, len(findings))
	for _, n := range findings {
		if n != nil && n.Kind == db.KindFinding {
			ids = append(ids, n.ID)
		}
	}
	if t != nil && t.ts != nil && len(ids) > 0 {
		if got, err := t.ts.FindingProofInfos(context.Background(), ids); err == nil {
			infos = got
		}
	}
	reported := make([]int64, 0)
	verified := make([]int64, 0)
	for _, id := range ids {
		info, ok := infos[id]
		if ok && (info.VerificationStatus == "verified" || info.Status == db.FindingConfirmed) {
			verified = append(verified, id)
		} else {
			reported = append(reported, id)
		}
	}
	sort.Slice(reported, func(i, j int) bool { return reported[i] < reported[j] })
	sort.Slice(verified, func(i, j int) bool { return verified[i] < verified[j] })
	return infos, map[string]any{
		"reported_unverified": reported,
		"verified":            verified,
		"note":                evidenceProjectionNote,
	}
}

func findingProofStatus(info db.FindingProofInfo, ok bool) string {
	if ok && (info.VerificationStatus == "verified" || info.Status == db.FindingConfirmed) {
		return "verified"
	}
	return "reported_unverified"
}
