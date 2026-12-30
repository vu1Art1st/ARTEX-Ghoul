package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ContractDigestSchemaVersion versions the snapshot shape used by the G1.2
// prompt/tool contract gate. Bump it only together with a reviewed migration.
const ContractDigestSchemaVersion = 1

// ContractSegment is one named piece of the system prompt. Production builders
// assemble prompts from promptSegment values; this is the stable input shape for
// the contract gate.
type ContractSegment struct {
	Name string
	Text string
}

// ContractToolInput is one model-visible tool contract: the tool name, top-level
// description and input JSON schema. Handler bodies are intentionally not part
// of the digest.
type ContractToolInput struct {
	Name        string
	Description string
	Schema      map[string]any
}

// ContractSegmentDigest is the canonicalized digest of one system segment.
type ContractSegmentDigest struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// ContractVolatile records metadata stripped before hashing. It is listed
// separately so a reviewer can see what was normalized away instead of letting
// a timestamp silently churn the stable digest.
type ContractVolatile struct {
	Kind        string `json:"kind"`
	Location    string `json:"location"`
	Placeholder string `json:"placeholder"`
}

// ContractToolDigest splits a tool contract into its semantic surface (tool
// name + parameter structure/types/required/enum/defaults) and its full
// model-visible text (including descriptions). Permission or parameter-semantics
// drift must be treated as review-required; documentation-only drift is still
// reported but classified separately.
type ContractToolDigest struct {
	Name           string `json:"name"`
	SemanticSHA256 string `json:"semantic_sha256"`
	FullSHA256     string `json:"full_sha256"`
}

// ContractSnapshot is the complete prompt/tool contract for one agent role.
type ContractSnapshot struct {
	SchemaVersion  int                     `json:"schema_version"`
	Role           string                  `json:"role"`
	SystemSegments []ContractSegmentDigest `json:"system_segments"`
	SystemSHA256   string                  `json:"system_sha256"`
	Tools          []ContractToolDigest    `json:"tools"`
	ToolsSHA256    string                  `json:"tools_sha256"`
	Volatile       []ContractVolatile      `json:"volatile,omitempty"`
}

// ContractDiff classifies drift so a semantic/permission change is never hidden
// behind a prose reword. System and semantic tool changes require review.
type ContractDiff struct {
	SystemChanges       []string `json:"system_changes,omitempty"`
	SemanticToolChanges []string `json:"semantic_tool_changes,omitempty"`
	ProseToolChanges    []string `json:"prose_tool_changes,omitempty"`
	VolatileChanges     []string `json:"volatile_changes,omitempty"`
}

func (d ContractDiff) Empty() bool {
	return len(d.SystemChanges) == 0 && len(d.SemanticToolChanges) == 0 &&
		len(d.ProseToolChanges) == 0 && len(d.VolatileChanges) == 0
}

var (
	contractTimestampRe = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:\s*(?:Z|[+-]\d{2}:?\d{2}|[A-Z]{2,5}))?\b`)
	// The runtime fallback warning describes the machine running the agent, not
	// the prompt/tool contract. It differs across hosts and is removed before
	// hashing (the host tool inventory block is removed by stripHostInventory).
	contractRuntimeFallbackRe = regexp.MustCompile(`(?m)^- 当前运行时回退：.*\n?`)
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NormalizeContractText canonicalizes line endings and trailing whitespace,
// strips host-specific runtime inventory, and replaces volatile timestamps with
// a fixed placeholder while returning the stripped metadata separately.
func NormalizeContractText(input, location string) (string, []ContractVolatile) {
	text := strings.ReplaceAll(input, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = stripHostInventory(text)
	text = contractRuntimeFallbackRe.ReplaceAllString(text, "")

	matches := contractTimestampRe.FindAllStringIndex(text, -1)
	var volatile []ContractVolatile
	if len(matches) > 0 {
		var b strings.Builder
		last := 0
		for i, m := range matches {
			b.WriteString(text[last:m[0]])
			b.WriteString("<timestamp>")
			volatile = append(volatile, ContractVolatile{
				Kind:        "timestamp",
				Location:    fmt.Sprintf("%s#%d", location, i),
				Placeholder: "<timestamp>",
			})
			last = m[1]
		}
		b.WriteString(text[last:])
		text = b.String()
	}

	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), volatile
}

func stripHostInventory(text string) string {
	const header = "\n\n【本机可用工具】\n"
	for {
		start := strings.Index(text, header)
		if start < 0 {
			return text
		}
		rest := text[start+len(header):]
		if next := strings.Index(rest, "\n\n【"); next >= 0 {
			text = text[:start] + rest[next:]
			continue
		}
		return text[:start]
	}
}

// CanonicalContractJSON serializes a value with deterministic object key order
// and sorted schema "required"/"enum" string arrays.
func CanonicalContractJSON(value any) (string, error) {
	normalized, err := canonicalContractValue(value)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func canonicalContractValue(v any) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if k == "required" || k == "enum" {
				if arr, ok := sortedContractStringArray(val); ok {
					out[k] = arr
					continue
				}
			}
			nv, err := canonicalContractValue(val)
			if err != nil {
				return nil, err
			}
			out[k] = nv
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			nv, err := canonicalContractValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = nv
		}
		return out, nil
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out, nil
	default:
		return v, nil
	}
}

func sortedContractStringArray(v any) ([]any, bool) {
	var strs []string
	switch t := v.(type) {
	case []any:
		for _, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			strs = append(strs, s)
		}
	case []string:
		strs = append(strs, t...)
	default:
		return nil, false
	}
	sort.Strings(strs)
	out := make([]any, len(strs))
	for i, s := range strs {
		out[i] = s
	}
	return out, true
}

func normalizeContractSchemaValue(v any, location string, stripDescriptions bool) (any, []ContractVolatile, error) {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		var volatile []ContractVolatile
		for k, val := range t {
			if stripDescriptions && k == "description" {
				continue
			}
			nv, vv, err := normalizeContractSchemaValue(val, location+"."+k, stripDescriptions)
			if err != nil {
				return nil, nil, err
			}
			out[k] = nv
			volatile = append(volatile, vv...)
		}
		return out, volatile, nil
	case []any:
		out := make([]any, len(t))
		var volatile []ContractVolatile
		for i, item := range t {
			nv, vv, err := normalizeContractSchemaValue(item, fmt.Sprintf("%s[%d]", location, i), stripDescriptions)
			if err != nil {
				return nil, nil, err
			}
			out[i] = nv
			volatile = append(volatile, vv...)
		}
		return out, volatile, nil
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out, nil, nil
	case string:
		norm, volatile := NormalizeContractText(t, location)
		return norm, volatile, nil
	default:
		return v, nil, nil
	}
}

func digestContractTool(tool ContractToolInput) (ContractToolDigest, []ContractVolatile, error) {
	descNorm, descVolatile := NormalizeContractText(tool.Description, "tool:"+tool.Name+":description")
	fullSchema, fullVolatile, err := normalizeContractSchemaValue(tool.Schema, "tool:"+tool.Name+":schema", false)
	if err != nil {
		return ContractToolDigest{}, nil, err
	}
	semanticSchema, _, err := normalizeContractSchemaValue(tool.Schema, "tool:"+tool.Name+":schema", true)
	if err != nil {
		return ContractToolDigest{}, nil, err
	}

	fullJSON, err := CanonicalContractJSON(map[string]any{
		"name":         tool.Name,
		"description":  descNorm,
		"input_schema": fullSchema,
	})
	if err != nil {
		return ContractToolDigest{}, nil, err
	}
	semanticJSON, err := CanonicalContractJSON(map[string]any{
		"name":         tool.Name,
		"input_schema": semanticSchema,
	})
	if err != nil {
		return ContractToolDigest{}, nil, err
	}

	volatile := append(descVolatile, fullVolatile...)
	return ContractToolDigest{
		Name:           tool.Name,
		SemanticSHA256: sha256Hex(semanticJSON),
		FullSHA256:     sha256Hex(fullJSON),
	}, volatile, nil
}

// BuildContractSnapshot builds the role contract from system segments and tool
// contracts. Segment order is preserved; tools are sorted by name.
func BuildContractSnapshot(role string, segments []ContractSegment, tools []ContractToolInput) (ContractSnapshot, error) {
	snap := ContractSnapshot{
		SchemaVersion:  ContractDigestSchemaVersion,
		Role:           role,
		SystemSegments: make([]ContractSegmentDigest, 0, len(segments)),
		Tools:          make([]ContractToolDigest, 0, len(tools)),
	}
	var allVolatile []ContractVolatile
	for _, seg := range segments {
		norm, volatile := NormalizeContractText(seg.Text, "system:"+seg.Name)
		snap.SystemSegments = append(snap.SystemSegments, ContractSegmentDigest{
			Name:   seg.Name,
			SHA256: sha256Hex(norm),
			Bytes:  len(norm),
		})
		allVolatile = append(allVolatile, volatile...)
	}
	sysJSON, err := CanonicalContractJSON(snap.SystemSegments)
	if err != nil {
		return ContractSnapshot{}, err
	}
	snap.SystemSHA256 = sha256Hex(sysJSON)

	sortedTools := append([]ContractToolInput(nil), tools...)
	sort.SliceStable(sortedTools, func(i, j int) bool { return sortedTools[i].Name < sortedTools[j].Name })
	seen := map[string]bool{}
	for _, tool := range sortedTools {
		if seen[tool.Name] {
			return ContractSnapshot{}, fmt.Errorf("duplicate tool contract %q", tool.Name)
		}
		seen[tool.Name] = true
		digest, volatile, err := digestContractTool(tool)
		if err != nil {
			return ContractSnapshot{}, err
		}
		snap.Tools = append(snap.Tools, digest)
		allVolatile = append(allVolatile, volatile...)
	}
	toolsJSON, err := CanonicalContractJSON(snap.Tools)
	if err != nil {
		return ContractSnapshot{}, err
	}
	snap.ToolsSHA256 = sha256Hex(toolsJSON)

	sort.SliceStable(allVolatile, func(i, j int) bool {
		if allVolatile[i].Location != allVolatile[j].Location {
			return allVolatile[i].Location < allVolatile[j].Location
		}
		if allVolatile[i].Kind != allVolatile[j].Kind {
			return allVolatile[i].Kind < allVolatile[j].Kind
		}
		return allVolatile[i].Placeholder < allVolatile[j].Placeholder
	})
	snap.Volatile = allVolatile
	return snap, nil
}

// contractToolsForRole returns the code-catalog tools visible to a role, plus
// that role's SDK default tools. It uses the read-only catalog constructors and
// never touches stores or model providers.
func contractToolsForRole(role string) ([]ContractToolInput, error) {
	if role != "planner" && role != "worker" {
		return nil, fmt.Errorf("unsupported contract role %q", role)
	}
	byName := map[string]ContractToolInput{}
	for _, seed := range BuiltinToolSeeds() {
		bound := false
		for _, a := range seed.Agents {
			if a == role {
				bound = true
				break
			}
		}
		if !bound {
			continue
		}
		byName[seed.Key] = ContractToolInput{Name: seed.Key, Description: seed.Desc, Schema: seed.Schema}
	}
	if role == "planner" {
		for _, tool := range guardedDefaultTools() {
			byName[tool.Name()] = ContractToolInput{Name: tool.Name(), Description: tool.Description(), Schema: tool.InputSchema()}
		}
	} else {
		for _, tool := range defaultToolsExcept("MultiEdit", "Glob", "Grep") {
			byName[tool.Name()] = ContractToolInput{Name: tool.Name(), Description: tool.Description(), Schema: tool.InputSchema()}
		}
	}
	out := make([]ContractToolInput, 0, len(byName))
	for _, tool := range byName {
		out = append(out, tool)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func contractSegmentsFromPrompt(segments []promptSegment) []ContractSegment {
	out := make([]ContractSegment, 0, len(segments))
	for _, seg := range segments {
		out = append(out, ContractSegment{Name: seg.Name, Text: seg.Text})
	}
	return out
}

// PlannerContractSnapshot collects the planner role's normalized system and
// tool contract at a caller-supplied clock (fixed-clock tests never depend on
// wall time because timestamps are normalized out too).
func PlannerContractSnapshot(goal, dataDir, workDir string, now time.Time) (ContractSnapshot, error) {
	tools, err := contractToolsForRole("planner")
	if err != nil {
		return ContractSnapshot{}, err
	}
	segments := plannerSystemSegments(goal, dataDir, workDir, "", nowStrAt(now))
	return BuildContractSnapshot("planner", contractSegmentsFromPrompt(segments), tools)
}

// WorkerContractSnapshot collects the worker role's normalized system and tool
// contract. Per-intent blocks (intent, L3 skeleton, refs, anchored assets) are
// deliberately not part of the worker system snapshot.
func WorkerContractSnapshot(proxyAddr, caCert, dataDir, runDir string, intranet bool, now time.Time) (ContractSnapshot, error) {
	tools, err := contractToolsForRole("worker")
	if err != nil {
		return ContractSnapshot{}, err
	}
	segments := workerSystemSegments(proxyAddr, caCert, dataDir, runDir, intranet, nowStrAt(now))
	return BuildContractSnapshot("worker", contractSegmentsFromPrompt(segments), tools)
}

// CompareContractSnapshots classifies drift between a reviewed baseline and the
// current contract. Tool membership and parameter semantics are semantic changes
// (review required), never silently merged into a prose-only diff.
func CompareContractSnapshots(baseline, actual ContractSnapshot) ContractDiff {
	var diff ContractDiff
	if baseline.Role != actual.Role {
		diff.SystemChanges = append(diff.SystemChanges, fmt.Sprintf("role %q -> %q", baseline.Role, actual.Role))
	}
	if baseline.SchemaVersion != actual.SchemaVersion {
		diff.SystemChanges = append(diff.SystemChanges, fmt.Sprintf("schema version %d -> %d", baseline.SchemaVersion, actual.SchemaVersion))
	}
	if baseline.SystemSHA256 != actual.SystemSHA256 {
		diff.SystemChanges = append(diff.SystemChanges, "system aggregate digest changed")
	}
	baseSeg := map[string]ContractSegmentDigest{}
	for _, seg := range baseline.SystemSegments {
		baseSeg[seg.Name] = seg
	}
	actualSeg := map[string]ContractSegmentDigest{}
	for _, seg := range actual.SystemSegments {
		actualSeg[seg.Name] = seg
	}
	for name, old := range baseSeg {
		cur, ok := actualSeg[name]
		if !ok {
			diff.SystemChanges = append(diff.SystemChanges, fmt.Sprintf("system segment %q removed", name))
			continue
		}
		if old.SHA256 != cur.SHA256 {
			diff.SystemChanges = append(diff.SystemChanges, fmt.Sprintf("system segment %q changed", name))
		}
	}
	for name := range actualSeg {
		if _, ok := baseSeg[name]; !ok {
			diff.SystemChanges = append(diff.SystemChanges, fmt.Sprintf("system segment %q added", name))
		}
	}

	baseTools := map[string]ContractToolDigest{}
	for _, tool := range baseline.Tools {
		baseTools[tool.Name] = tool
	}
	actualTools := map[string]ContractToolDigest{}
	for _, tool := range actual.Tools {
		actualTools[tool.Name] = tool
	}
	for name, old := range baseTools {
		cur, ok := actualTools[name]
		if !ok {
			diff.SemanticToolChanges = append(diff.SemanticToolChanges, fmt.Sprintf("tool %q removed (permission surface changed)", name))
			continue
		}
		if old.SemanticSHA256 != cur.SemanticSHA256 {
			diff.SemanticToolChanges = append(diff.SemanticToolChanges, fmt.Sprintf("tool %q parameter/permission semantics changed", name))
		} else if old.FullSHA256 != cur.FullSHA256 {
			diff.ProseToolChanges = append(diff.ProseToolChanges, fmt.Sprintf("tool %q description/text changed", name))
		}
	}
	for name := range actualTools {
		if _, ok := baseTools[name]; !ok {
			diff.SemanticToolChanges = append(diff.SemanticToolChanges, fmt.Sprintf("tool %q added (permission surface changed)", name))
		}
	}
	baseVol, _ := CanonicalContractJSON(baseline.Volatile)
	actualVol, _ := CanonicalContractJSON(actual.Volatile)
	if baseVol != actualVol {
		diff.VolatileChanges = append(diff.VolatileChanges, "volatile metadata listing changed")
	}
	sort.Strings(diff.SystemChanges)
	sort.Strings(diff.SemanticToolChanges)
	sort.Strings(diff.ProseToolChanges)
	sort.Strings(diff.VolatileChanges)
	return diff
}

func isChainskelInjectionCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "chainskel" {
		return false
	}
	switch sel.Sel.Name {
	case "ForIntent", "RefsGuideForIntent", "Section":
		return true
	default:
		return false
	}
}

func exprContainsChainskelInjection(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if ok && isChainskelInjectionCall(call) {
			found = true
		}
		return !found
	})
	return found
}

// CheckWorkerChainSkelInjectionPosition checks that agent/worker.go injects the
// L3 chainskel skeleton through renderWorkerIntentContext (the first user
// context block) and never appends it to sysBody / a system builder.
func CheckWorkerChainSkelInjectionPosition(source []byte) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "worker.go", source, 0)
	if err != nil {
		return fmt.Errorf("parse worker.go: %w", err)
	}
	foundAny := false
	foundUserContext := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		callsSkeleton := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if ok && isChainskelInjectionCall(call) {
				callsSkeleton = true
			}
			return true
		})
		if !callsSkeleton {
			continue
		}
		foundAny = true
		if fn.Name.Name == "renderWorkerIntentContext" {
			foundUserContext = true
		}
		if strings.Contains(strings.ToLower(fn.Name.Name), "system") {
			return fmt.Errorf("worker.go: L3 chainskel injection found in system builder %s", fn.Name.Name)
		}
		bad := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			lhsSysBody := false
			for _, lhs := range assign.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name == "sysBody" {
					lhsSysBody = true
				}
			}
			if !lhsSysBody {
				return true
			}
			for _, rhs := range assign.Rhs {
				if exprContainsChainskelInjection(rhs) {
					bad = true
				}
			}
			return true
		})
		if bad {
			return fmt.Errorf("worker.go: L3 chainskel injection assigned to sysBody in %s", fn.Name.Name)
		}
	}
	if !foundAny {
		return fmt.Errorf("worker.go: no L3 chainskel injection call found")
	}
	if !foundUserContext {
		return fmt.Errorf("worker.go: renderWorkerIntentContext must inject the L3 chainskel skeleton into the user context")
	}
	return nil
}
