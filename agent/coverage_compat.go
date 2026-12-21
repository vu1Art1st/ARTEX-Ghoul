package agent

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/Autumn-27/artex/db"
	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// writeRawTool is writeTool for a handler that validates its own raw JSON input.
func writeRawTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema, RawInput: true,
		Permissions: func(context.Context, json.RawMessage, acperm.Context) acperm.Decision { return acperm.Allowed() },
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			return run(ctx, in)
		},
	})
}

// SetTaskTrafficChecker injects the task traffic ownership check for record_coverage.
func (t *ToolSet) SetTaskTrafficChecker(fn func(ctx context.Context, taskID int64, trafficID string) (bool, error)) {
	t.taskTrafficChecker = fn
}

// frontierSummaryFn is used by tests; normal path loads from AssetStore.
func (t *ToolSet) SetCoverageFrontierSummary(fn func(int64) (*db.CoverageFrontierReport, error)) {
	t.frontierSummaryFn = fn
}

// TaskTrafficCaptureChecker is implemented by a FindingRecorder that can verify
// a traffic id belongs to a task (BaaRai B4 record_coverage).
type TaskTrafficCaptureChecker interface {
	TrafficExistsForTask(ctx context.Context, taskID int64, trafficID string) (bool, error)
}

var probeURLRe = regexp.MustCompile(`(?i)https?://(?:\[[0-9a-f:.]+\][^\s"'<>\\)\];|&]*|[^\s"'<>\\)\];|&]+)`)

// SetTrafficProofChecker wires the legacy single-arg traffic proof checker.
func (t *ToolSet) SetTrafficProofChecker(fn func(ctx context.Context, trafficID string) (bool, error)) {
	t.trafficProofChecker = fn
}
