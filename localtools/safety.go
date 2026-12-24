package localtools

import (
	"context"
	"encoding/json"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// ExecSafetyCheck runs the same catastrophic-command floor as the built-in
// Bash tool against a shell command line. It returns the deny message and true
// when the command must not run. The exec YAML tool calls this both from its
// permission check and directly before execution so a direct Call cannot skip
// the floor.
func ExecSafetyCheck(command string) (string, bool) {
	raw, err := json.Marshal(map[string]any{"command": command})
	if err != nil {
		return "invalid command", true
	}
	dec := actool.NewBash().CheckPermissions(context.Background(), raw, permission.Context{})
	if dec.Behavior == permission.Deny {
		if dec.Message != "" {
			return dec.Message, true
		}
		return "denied by command safety floor", true
	}
	return "", false
}
