package agent

import "testing"

func TestReportFindingSchemaIncludesProofFields(t *testing.T) {
	found := false
	for _, seed := range BuiltinToolSeeds() {
		if seed.Key != "report_finding" {
			continue
		}
		found = true
		props, _ := seed.Schema["properties"].(map[string]any)
		for _, name := range []string{"counterevidence", "confidence_rationale"} {
			if _, ok := props[name]; !ok {
				t.Fatalf("report_finding schema missing %q", name)
			}
		}
	}
	if !found {
		t.Fatal("report_finding seed not found")
	}
}
