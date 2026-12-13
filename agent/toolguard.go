// Ported from RuoJi6/ARTEX@c556195 agent/assembly.go (guardedDefaultTools)
package agent

import (
	"github.com/Autumn-27/artex/internal/toolguard"
	actool "github.com/Autumn-27/norma/tool"
)

// guardedDefaultTools returns the SDK default tool set with Bash replaced by the
// resource-guarded variant (memory/PID/timeout/output caps, task-local TMPDIR).
// GHOUL_TOOL_GUARD=off keeps the plain SDK tool.
func guardedDefaultTools() []actool.CoreTool {
	return guardToolSet(actool.DefaultTools())
}

// guardToolSet swaps any tool named Bash for toolguard.NewBash(). Every agent
// role builds its base list through this, so no role can bypass the guard.
func guardToolSet(tools []actool.CoreTool) []actool.CoreTool {
	if !toolguard.Enabled() {
		return tools
	}
	for i, t := range tools {
		if t.Name() == "Bash" {
			tools[i] = toolguard.NewBash()
		}
	}
	return tools
}
