package agent

// G1.6 test-only source-version fidelity observer. This file verifies that the
// synthetic manifest model matches the real transcript, cold-graph covers and
// handoff snapshot types without changing production behavior or rewriting raw
// material. Removing this observer/test file leaves production code untouched.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

type sfTestRef struct {
	SourceID      string `json:"source_id"`
	Version       string `json:"version"`
	FieldPath     string `json:"field_path"`
	ContentSHA256 string `json:"content_sha256"`
}

type sfTestSource struct {
	SourceID      string            `json:"source_id"`
	Version       string            `json:"version"`
	FieldPath     string            `json:"field_path"`
	Content       string            `json:"content"`
	ContentSHA256 string            `json:"content_sha256"`
	Kind          string            `json:"kind"`
	Conditions    map[string]string `json:"conditions,omitempty"`
	DerivedFrom   []sfTestRef       `json:"derived_from,omitempty"`
	CoversMembers []int64           `json:"covers_members,omitempty"`
}

type sfTestManifestEntry struct {
	SourceID       string            `json:"source_id"`
	Version        string            `json:"version"`
	FieldPath      string            `json:"field_path"`
	ContentSHA256  string            `json:"content_sha256"`
	Kind           string            `json:"kind"`
	Conditions     map[string]string `json:"conditions,omitempty"`
	DerivedFrom    []sfTestRef       `json:"derived_from,omitempty"`
	ReferencesPrev []string          `json:"references_versions,omitempty"`
	ResolvedRefs   int               `json:"resolved_refs"`
	UnresolvedRefs int               `json:"unresolved_refs"`
	CoversMembers  []int64           `json:"covers_members,omitempty"`
	StaleReference bool              `json:"stale_reference"`
	IsCurrent      bool              `json:"is_current"`
}

func sfTestSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// buildSFTestManifest mirrors the source_id+version+field_path+content_sha256
// manifest key used by the offline G1.6 observer.
func buildSFTestManifest(sources []sfTestSource, current map[string]string) []sfTestManifestEntry {
	byKey := map[string]sfTestSource{}
	for _, s := range sources {
		if s.ContentSHA256 == "" {
			s.ContentSHA256 = sfTestSHA(s.Content)
		}
		key := s.SourceID + "|" + s.Version + "|" + s.FieldPath + "|" + s.ContentSHA256
		byKey[key] = s
	}
	out := make([]sfTestManifestEntry, 0, len(sources))
	for _, s := range sources {
		if s.ContentSHA256 == "" {
			s.ContentSHA256 = sfTestSHA(s.Content)
		}
		entry := sfTestManifestEntry{
			SourceID: s.SourceID, Version: s.Version, FieldPath: s.FieldPath,
			ContentSHA256: s.ContentSHA256, Kind: s.Kind,
			Conditions: s.Conditions, CoversMembers: append([]int64(nil), s.CoversMembers...),
		}
		stale := false
		for _, ref := range s.DerivedFrom {
			entry.DerivedFrom = append(entry.DerivedFrom, ref)
			entry.ReferencesPrev = append(entry.ReferencesPrev, ref.SourceID+"@"+ref.Version)
			key := ref.SourceID + "|" + ref.Version + "|" + ref.FieldPath + "|" + ref.ContentSHA256
			if _, ok := byKey[key]; ok {
				entry.ResolvedRefs++
			} else {
				entry.UnresolvedRefs++
				stale = true
			}
			if cur, ok := current[ref.SourceID]; ok && cur != ref.Version {
				stale = true
			}
		}
		if s.Kind == "summary" && len(s.DerivedFrom) == 0 {
			stale = true
		}
		entry.StaleReference = stale
		versionCurrent := true
		if cur, ok := current[s.SourceID]; ok && cur != s.Version {
			versionCurrent = false
		}
		entry.IsCurrent = s.Kind == "original" && versionCurrent
		if s.Kind == "summary" {
			entry.IsCurrent = versionCurrent && !stale
		}
		out = append(out, entry)
	}
	return out
}

func TestSourceFidelityObserverMatchesTranscriptColdGraphAndHandoff(t *testing.T) {
	conditions := map[string]string{"platform": "synthetic-portal", "version": "1.2"}
	aV1Text := "SYNTH_GO_G16_A_V1_ENDPOINT=http://10.0.0.1/v1"
	aV2Text := "SYNTH_GO_G16_A_V2_ENDPOINT=http://10.0.0.1/v2"
	bV1Text := "SYNTH_GO_G16_SUMMARY_B_FROM_A_V1"
	cText := "SYNTH_GO_G16_BROKEN_REFERENCE_C"

	// 1) Cold-graph grouping provides real coverage member ids for digest B.
	fact1 := cgNode{ID: 1, Kind: db.KindFact}
	fact2 := cgNode{ID: 2, Kind: db.KindFact}
	digestNode := cgNode{ID: 3, Kind: db.KindDigest}
	g := newColdGraph(
		[]cgNode{fact1, fact2, digestNode},
		[]cgEdge{
			{From: 1, Rel: "yields", To: 2},
			{From: 3, Rel: db.RelCovers, To: 1},
			{From: 3, Rel: db.RelCovers, To: 2},
		},
	)
	cold := g.structuralCold(map[int64]bool{})
	if !cold[1] || !cold[2] || cold[3] {
		t.Fatalf("cold set=%v want facts 1,2 cold and digest 3 excluded", cold)
	}
	blocks := g.group(cold, coldParams{R: 0, K: 2})
	if len(blocks) != 1 || len(blocks[0].Members) != 2 || blocks[0].Members[0] != 1 || blocks[0].Members[1] != 2 {
		t.Fatalf("cold blocks=%+v want members [1 2]", blocks)
	}

	// 2) Synthetic source manifest: A v1, A v2, B summary from A v1, broken C.
	sources := []sfTestSource{
		{SourceID: "A", Version: "v1", FieldPath: "auth.endpoint", Content: aV1Text, Kind: "original", Conditions: conditions},
		{SourceID: "A", Version: "v2", FieldPath: "auth.endpoint", Content: aV2Text, Kind: "original", Conditions: conditions},
		{
			SourceID: "B", Version: "v1", FieldPath: "auth.endpoint", Content: bV1Text, Kind: "summary",
			Conditions: conditions,
			DerivedFrom: []sfTestRef{{
				SourceID: "A", Version: "v1", FieldPath: "auth.endpoint", ContentSHA256: sfTestSHA(aV1Text),
			}},
			CoversMembers: blocks[0].Members,
		},
		{
			SourceID: "C", Version: "v1", FieldPath: "auth.endpoint", Content: cText, Kind: "reference",
			Conditions: conditions,
			DerivedFrom: []sfTestRef{{
				SourceID: "A", Version: "v999", FieldPath: "auth.endpoint", ContentSHA256: sfTestSHA("missing"),
			}},
		},
	}
	current := map[string]string{"A": "v2"}
	manifest := buildSFTestManifest(sources, current)
	byID := map[string]sfTestManifestEntry{}
	for _, e := range manifest {
		byID[e.SourceID+"@"+e.Version] = e
	}
	if byID["A@v1"].IsCurrent || !byID["A@v2"].IsCurrent {
		t.Fatalf("current A entries wrong: v1=%v v2=%v", byID["A@v1"].IsCurrent, byID["A@v2"].IsCurrent)
	}
	b := byID["B@v1"]
	if b.IsCurrent || !b.StaleReference || b.ResolvedRefs != 1 || b.UnresolvedRefs != 0 {
		t.Fatalf("summary B must reference A v1 but not be current A v2: %+v", b)
	}
	if len(b.ReferencesPrev) != 1 || b.ReferencesPrev[0] != "A@v1" {
		t.Fatalf("summary B references=%v want [A@v1]", b.ReferencesPrev)
	}
	if len(b.CoversMembers) != 2 || b.CoversMembers[0] != 1 || b.CoversMembers[1] != 2 {
		t.Fatalf("summary B covers=%v want cold block members [1 2]", b.CoversMembers)
	}
	c := byID["C@v1"]
	if c.IsCurrent || c.UnresolvedRefs != 1 || !c.StaleReference {
		t.Fatalf("broken reference C must remain unresolved/stale: %+v", c)
	}

	// 3) Transcript temp-dir snapshot: boundary-aware API view loses the old
	// original while raw JSONL survives untouched for readback/audit.
	dir := t.TempDir()
	store := transcript.NewStore(dir)
	w := store.NewWriter("exp0-g16", "")
	w.RecordMessage(llm.UserText(aV2Text), llm.Usage{})
	boundary := llm.BoundaryMeta{Trigger: "auto", MessagesSummarized: 1}
	// Compaction persists the boundary marker in the message stream (the view
	// llm.MessagesForAPI slices on) plus the separate observability record.
	w.RecordMessage(llm.BoundaryMessage(boundary), llm.Usage{})
	w.RecordBoundary(boundary)
	w.RecordMessage(llm.UserText(bV1Text), llm.Usage{})
	if err := w.Err(); err != nil {
		t.Fatalf("transcript writer error: %v", err)
	}
	path := store.MainPath("exp0-g16")
	rawBefore, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := store.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	allMsgs, _ := transcript.Messages(recs)
	apiMsgs := llm.MessagesForAPI(allMsgs)
	var apiText strings.Builder
	for _, m := range apiMsgs {
		apiText.WriteString(m.Text())
	}
	if strings.Contains(apiText.String(), aV2Text) {
		t.Fatal("post-boundary API view must not expose the pre-boundary A v2 original")
	}
	if !strings.Contains(apiText.String(), bV1Text) {
		t.Fatal("post-boundary API view should contain the synthetic stale summary B")
	}
	rawAfter, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawBefore) != string(rawAfter) {
		t.Fatal("observer must not rewrite raw transcript material")
	}

	// 4) Handoff snapshot round-trip keeps fields and content hash; the stale
	// v1 reference does not match the current node content/version.
	staleRef := db.PlannerHandoffReference{
		Kind: "node", ID: 1, Version: 1,
		Fingerprint: byID["A@v1"].ContentSHA256, Available: true,
	}
	content := db.PlannerHandoffContent{
		FormatVersion:    db.PlannerHandoffFormatVersion,
		Todos:            []db.PlannerHandoffTodo{{ID: "todo-1", Content: "verify current A v2", Status: "pending", References: []db.PlannerHandoffReference{staleRef}}},
		Decision:         "keep synthetic handoff decision",
		NextDependencies: "synthetic dependency",
		Basis: db.PlannerHandoffBasis{
			ContractFingerprint: "synthetic-contract-v1",
			EvidenceFingerprint: "synthetic-evidence-v1",
			References:          []db.PlannerHandoffReference{staleRef},
		},
	}
	if err := db.ValidatePlannerHandoffContent(content); err != nil {
		t.Fatalf("handoff content invalid: %v", err)
	}
	hashBefore, err := db.PlannerHandoffContentHash(content)
	if err != nil {
		t.Fatal(err)
	}
	row := map[string]any{
		"task_id": int64(1), "exploration_id": int64(2), "version": int64(1),
		"generated_at": time.Unix(0, 0).UTC().Format(time.RFC3339Nano),
		"committed_at": time.Unix(0, 0).UTC().Format(time.RFC3339Nano),
		"checked_at":   time.Unix(0, 0).UTC().Format(time.RFC3339Nano),
		"content":      content, "content_hash": hashBefore,
	}
	rawRow, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rawRow, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["content_hash"] != hashBefore || decoded["content"] == nil {
		t.Fatal("handoff archive round-trip lost content_hash/content")
	}
	if staleRef.Version == 2 || staleRef.Fingerprint == byID["A@v2"].ContentSHA256 {
		t.Fatal("synthetic handoff reference should be stale against current A v2")
	}
}
