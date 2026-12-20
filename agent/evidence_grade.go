// B12（0.1.8 新特性重写，无源码）：Finding 伪证据分级。
// 设计依据：《反蜜罐的一些思考（1）》§2.3.5：仅独立远端实证可记为 remote_target_observed；
// 外部自述默认 untrusted_source_assertion；模型不得自填 remote_target_observed 扩大结论。
package agent

import "strings"

const (
	EvidenceGradeUntrusted      = "untrusted_source_assertion"
	EvidenceGradeRemoteObserved = "remote_target_observed"
)

// NormalizeEvidenceGrade 归一化模型可声明的证据等级：只接受 untrusted_source_assertion；
// 模型自填 remote_target_observed 一律降级为 untrusted（独立远端实证只能由平台证据链判定）。
func NormalizeEvidenceGrade(grade string) string {
	if strings.TrimSpace(grade) == EvidenceGradeRemoteObserved {
		return EvidenceGradeUntrusted
	}
	return EvidenceGradeUntrusted
}
