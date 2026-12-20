// Ported from IcebergN2026/artex-ld@f89a374 server/conversations.go（startTriggeredRun 的调用记录版，B4）
package server

// startTriggeredRunWithInvocations 与 StartTriggeredRun 同义，额外携带 finding 调用引用，
// 会话创建后回填 finding_agent_invocations.conversation_id。返回是否成功入队。
func (s *Server) startTriggeredRunWithInvocations(agentKey, title, message string, taskID int64, mergeable bool, taskDesc, taskGoal string, invocations []findingInvocationRef) bool {
	if s.m.pg == nil || s.chatAgentRef() == nil {
		return false
	}
	cfg := s.readTriggerBehavior(agentKey)
	s.queueMu.Lock()
	s.triggerCfg[agentKey] = cfg
	s.triggerQ[agentKey] = append(s.triggerQ[agentKey], triggeredRun{agentKey: agentKey, title: title, message: message, taskID: taskID, taskDesc: taskDesc, taskGoal: taskGoal, mergeable: mergeable, invocations: invocations})
	s.pumpLocked(agentKey)
	s.queueMu.Unlock()
	return true
}
