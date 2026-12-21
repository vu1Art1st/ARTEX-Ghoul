package agent

import (
	"encoding/json"
	"io"
	"strings"
)

// canonicalToolInput canonicalizes JSON tool input for anti-poll comparison.
func canonicalToolInput(inputJSON string) string {
	dec := json.NewDecoder(strings.NewReader(inputJSON))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) == nil && dec.Decode(new(any)) == io.EOF {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return strings.Join(strings.Fields(inputJSON), " ")
}

// quoteHookRefusals is a minimal compatibility shim for platforms without the
// full platform-voice quote rule table.
func quoteHookRefusals(s string) string { return s }
