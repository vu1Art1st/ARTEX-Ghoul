package agent

import (
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func toolNames(tools []actool.CoreTool) map[string]bool {
	out := map[string]bool{}
	for _, t := range tools {
		out[t.Name()] = true
	}
	return out
}

func TestTaskArtifactsGateToolList(t *testing.T) {
	t.Setenv("GHOUL_TASK_ARTIFACTS", "")
	t.Setenv("ARTEX_TASK_ARTIFACTS", "")
	ts := NewToolSet(nil, "worker")
	if names := toolNames(ts.WorkerTools()); names["save_evidence"] || names["list_artifacts"] {
		t.Fatalf("default-off worker tools unexpectedly include artifact tools: %v", names)
	}
	t.Setenv("GHOUL_TASK_ARTIFACTS", "on")
	if names := toolNames(ts.WorkerTools()); !names["save_evidence"] || !names["list_artifacts"] {
		t.Fatalf("enabled worker tools missing artifact tools: %v", names)
	}
	// GHOUL_* wins over legacy ARTEX_*.
	t.Setenv("GHOUL_TASK_ARTIFACTS", "off")
	t.Setenv("ARTEX_TASK_ARTIFACTS", "on")
	if TaskArtifactsEnabled() {
		t.Fatal("GHOUL_TASK_ARTIFACTS=off must win over ARTEX_TASK_ARTIFACTS=on")
	}
}
