package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// agentToolTestPrefix returns a unique prefix so parallel/repeated runs against
// the same isolated test database never collide, plus a cleanup that removes only
// rows created under that prefix.
func agentToolTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	prefix := fmt.Sprintf("regtest-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM agent_tool_registry WHERE name LIKE $1 OR project_id LIKE $1 OR conversation_id LIKE $1 OR owner_user_id LIKE $1`, prefix+"%")
		_, _ = d.Exec(`DELETE FROM agent_tool_paths WHERE path LIKE $1 OR project_id LIKE $1 OR conversation_id LIKE $1 OR owner_user_id LIKE $1`, "/opt/"+prefix+"%")
		_, _ = d.Exec(`DELETE FROM agent_tool_paths WHERE project_id LIKE $1 OR conversation_id LIKE $1 OR owner_user_id LIKE $1`, prefix+"%")
		d.Close()
	})
	return d, prefix
}

func TestAgentToolRegistryToolsCRUD(t *testing.T) {
	d, prefix := agentToolTestDB(t)
	ctx := context.Background()
	p1 := prefix + "-p1"
	c1, c2 := prefix+"-c1", prefix+"-c2"

	// --- global upsert (project/conversation are forced empty for global) ---
	glob, err := d.UpsertAgentTool(ctx, AgentTool{
		Scope: AgentToolScopeGlobal, ProjectID: "ignored", ConversationID: "ignored",
		Name: prefix + "-glob", Command: "/usr/bin/env", Args: []string{"-i", "--"},
		Env: map[string]string{"A": "1"}, Version: "1.0", Source: "build",
		HealthCheck: []string{"--version"}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("upsert global: %v", err)
	}
	if glob.ID <= 0 || glob.Scope != AgentToolScopeGlobal || glob.ProjectID != "" || glob.ConversationID != "" {
		t.Fatalf("global keying wrong: %+v", glob)
	}
	if glob.Status != AgentToolStatusRegistered || !glob.Enabled || glob.Version != "1.0" || glob.Source != "build" {
		t.Fatalf("global fields wrong: %+v", glob)
	}
	if len(glob.Args) != 2 || glob.Args[0] != "-i" || glob.Args[1] != "--" || glob.Env["A"] != "1" || len(glob.HealthCheck) != 1 {
		t.Fatalf("global JSONB fields wrong: %+v", glob)
	}
	if glob.CreatedAt.IsZero() || glob.UpdatedAt.IsZero() {
		t.Fatalf("timestamps missing: %+v", glob)
	}

	// Re-register the same name in the same scope → same row (unique key upsert).
	updated, err := d.UpsertAgentTool(ctx, AgentTool{
		Scope: AgentToolScopeGlobal, Name: prefix + "-glob", Command: "/bin/echo", Args: []string{"hi"},
		Env: map[string]string{"B": "2"}, Version: "2.0", Source: "release",
		HealthCheck: []string{"hi"}, Enabled: false, Status: AgentToolStatusVerified,
		SharedAssetID: 7, SharedVersion: 2,
	})
	if err != nil {
		t.Fatalf("upsert global again: %v", err)
	}
	if updated.ID != glob.ID {
		t.Fatalf("upsert should reuse id: got %d want %d", updated.ID, glob.ID)
	}
	if !updated.CreatedAt.Equal(glob.CreatedAt) || updated.UpdatedAt.Before(glob.UpdatedAt) {
		t.Fatalf("timestamps not preserved: before=%+v after=%+v", glob, updated)
	}
	if updated.Command != "/bin/echo" || updated.Enabled || updated.Status != AgentToolStatusVerified || updated.SharedAssetID != 7 || updated.SharedVersion != 2 {
		t.Fatalf("upsert did not update fields: %+v", updated)
	}
	if len(updated.Args) != 1 || updated.Args[0] != "hi" || updated.Env["B"] != "2" || len(updated.Env) != 1 {
		t.Fatalf("upsert did not replace args/env: %+v", updated)
	}
	var dupCount int
	if err := d.QueryRow(`SELECT count(*) FROM agent_tool_registry WHERE owner_user_id='' AND name=$1`, prefix+"-glob").Scan(&dupCount); err != nil || dupCount != 1 {
		t.Fatalf("unique key violated: count=%d err=%v", dupCount, err)
	}

	// --- project / session keying ---
	proj, err := d.UpsertAgentTool(ctx, AgentTool{Scope: "project", ProjectID: p1, ConversationID: c1, Name: prefix + "-proj", Command: "/bin/true", Enabled: true})
	if err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	if proj.ProjectID != p1 || proj.ConversationID != "" || proj.Scope != AgentToolScopeProject {
		t.Fatalf("project row must key on project only: %+v", proj)
	}
	sessChat, err := d.UpsertAgentTool(ctx, AgentTool{Scope: "session", ConversationID: c1, Name: prefix + "-chat", Command: "/bin/true", Enabled: true})
	if err != nil {
		t.Fatalf("upsert chat session: %v", err)
	}
	if sessChat.ProjectID != "" || sessChat.ConversationID != c1 || sessChat.Scope != AgentToolScopeSession {
		t.Fatalf("chat session row wrong: %+v", sessChat)
	}
	sessTask, err := d.UpsertAgentTool(ctx, AgentTool{Scope: "session", ProjectID: p1, Name: prefix + "-stask", Command: "/bin/true", Enabled: true})
	if err != nil {
		t.Fatalf("upsert task session: %v", err)
	}
	if sessTask.ProjectID != p1 || sessTask.ConversationID != "" || sessTask.Scope != AgentToolScopeSession {
		t.Fatalf("task session row wrong: %+v", sessTask)
	}
	// "conversation" is accepted as a legacy alias for session.
	alias, err := d.UpsertAgentTool(ctx, AgentTool{Scope: "conversation", ConversationID: c2, Name: prefix + "-alias", Command: "/bin/true", Enabled: true})
	if err != nil || alias.Scope != AgentToolScopeSession || alias.ConversationID != c2 {
		t.Fatalf("conversation alias: %+v err=%v", alias, err)
	}

	// --- validation errors leave no rows behind ---
	badCases := []struct {
		name string
		item AgentTool
	}{
		{"empty name", AgentTool{Scope: "global", Command: "/bin/true"}},
		{"empty command", AgentTool{Scope: "global", Name: prefix + "-bad1"}},
		{"bad scope", AgentTool{Scope: "bogus", Name: prefix + "-bad2", Command: "/bin/true"}},
		{"project without context", AgentTool{Scope: "project", Name: prefix + "-bad3", Command: "/bin/true"}},
		{"session without context", AgentTool{Scope: "session", Name: prefix + "-bad4", Command: "/bin/true"}},
		{"bad status", AgentTool{Scope: "global", Name: prefix + "-bad5", Command: "/bin/true", Status: "weird"}},
		{"negative shared", AgentTool{Scope: "global", Name: prefix + "-bad6", Command: "/bin/true", SharedAssetID: -1}},
	}
	for _, tc := range badCases {
		if _, err := d.UpsertAgentTool(ctx, tc.item); err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		}
	}
	var badRows int
	_ = d.QueryRow(`SELECT count(*) FROM agent_tool_registry WHERE name LIKE $1`, prefix+"-bad%").Scan(&badRows)
	if badRows != 0 {
		t.Fatalf("validation errors should not insert rows, got %d", badRows)
	}

	// --- GetAgentTool ---
	got, err := d.GetAgentTool(ctx, proj.ID)
	if err != nil || got == nil || got.Name != prefix+"-proj" || got.ProjectID != p1 {
		t.Fatalf("GetAgentTool: %+v err=%v", got, err)
	}
	if missing, err := d.GetAgentTool(ctx, 999999999); err != nil || missing != nil {
		t.Fatalf("missing GetAgentTool: %+v err=%v", missing, err)
	}
	if missing, err := d.GetAgentTool(ctx, 0); err != nil || missing != nil {
		t.Fatalf("zero GetAgentTool: %+v err=%v", missing, err)
	}

	// --- UpdateAgentToolStatus ---
	if err := d.UpdateAgentToolStatus(ctx, proj.ID, AgentToolStatusUnverified, "exit code 3: boom"); err != nil {
		t.Fatalf("UpdateAgentToolStatus: %v", err)
	}
	got, _ = d.GetAgentTool(ctx, proj.ID)
	if got.Status != AgentToolStatusUnverified || got.LastError != "exit code 3: boom" {
		t.Fatalf("status not persisted: %+v", got)
	}
	if err := d.UpdateAgentToolStatus(ctx, proj.ID, AgentToolStatusVerified, ""); err != nil {
		t.Fatalf("UpdateAgentToolStatus verified: %v", err)
	}
	got, _ = d.GetAgentTool(ctx, proj.ID)
	if got.Status != AgentToolStatusVerified || got.LastError != "" {
		t.Fatalf("status clear failed: %+v", got)
	}
	if err := d.UpdateAgentToolStatus(ctx, proj.ID, "weird", ""); err == nil {
		t.Fatal("invalid status accepted")
	}
	if err := d.UpdateAgentToolStatus(ctx, 999999999, AgentToolStatusVerified, ""); err == nil {
		t.Fatal("missing id status update accepted")
	}

	// --- SetAgentToolShared ---
	if err := d.SetAgentToolShared(ctx, proj.ID, 42, 3); err != nil {
		t.Fatalf("SetAgentToolShared: %v", err)
	}
	got, _ = d.GetAgentTool(ctx, proj.ID)
	if got.SharedAssetID != 42 || got.SharedVersion != 3 {
		t.Fatalf("shared link not persisted: %+v", got)
	}
	if err := d.SetAgentToolShared(ctx, 999999999, 1, 1); err == nil {
		t.Fatal("missing id shared update accepted")
	}
	if err := d.SetAgentToolShared(ctx, proj.ID, -1, 1); err == nil {
		t.Fatal("negative shared asset accepted")
	}

	// --- ListAllAgentTools: admin view across contexts + owner filter ---
	all, err := d.ListAllAgentTools(ctx, "")
	if err != nil {
		t.Fatalf("ListAllAgentTools: %v", err)
	}
	byName := map[string]AgentTool{}
	order := []string{}
	for _, item := range all {
		if strings.HasPrefix(item.Name, prefix) {
			byName[item.Name] = item
			order = append(order, item.Name)
		}
	}
	for _, want := range []string{prefix + "-glob", prefix + "-proj", prefix + "-chat", prefix + "-stask", prefix + "-alias"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("ListAllAgentTools missing %s (have %v)", want, order)
		}
	}
	// Ordering: session rows first, then project, then global.
	pos := map[string]int{}
	for i, n := range order {
		pos[n] = i
	}
	if !(pos[prefix+"-chat"] < pos[prefix+"-proj"] && pos[prefix+"-alias"] < pos[prefix+"-proj"] && pos[prefix+"-proj"] < pos[prefix+"-glob"]) {
		t.Fatalf("scope ordering wrong: %v", order)
	}

	otherOwner := prefix + "-owner"
	other, err := d.UpsertAgentTool(ctx, AgentTool{OwnerUserID: otherOwner, Scope: "global", Name: prefix + "-other", Command: "/bin/true", Enabled: true})
	if err != nil {
		t.Fatalf("upsert other owner: %v", err)
	}
	allPlatform, _ := d.ListAllAgentTools(ctx, "")
	for _, item := range allPlatform {
		if item.ID == other.ID {
			t.Fatalf("ListAllAgentTools(empty owner) must not include another owner's row: %+v", item)
		}
	}
	allOther, _ := d.ListAllAgentTools(ctx, otherOwner)
	if len(allOther) != 1 || allOther[0].ID != other.ID {
		t.Fatalf("ListAllAgentTools(owner) = %+v", allOther)
	}
	// ResolveAgentTool only sees the platform owner's rows.
	if resolved, err := d.ResolveAgentTool(ctx, "", "", prefix+"-other"); err != nil || resolved != nil {
		t.Fatalf("ResolveAgentTool must ignore other owner rows: %+v err=%v", resolved, err)
	}

	// --- DeleteAgentTool ---
	if ok, err := d.DeleteAgentTool(ctx, other.ID); err != nil || !ok {
		t.Fatalf("DeleteAgentTool: ok=%v err=%v", ok, err)
	}
	if ok, err := d.DeleteAgentTool(ctx, other.ID); err != nil || ok {
		t.Fatalf("second DeleteAgentTool: ok=%v err=%v", ok, err)
	}
	if got, _ := d.GetAgentTool(ctx, other.ID); got != nil {
		t.Fatalf("row survived delete: %+v", got)
	}
}

func TestAgentToolRegistryResolution(t *testing.T) {
	d, prefix := agentToolTestDB(t)
	ctx := context.Background()
	p1, p2 := prefix+"-p1", prefix+"-p2"
	c1, c2 := prefix+"-c1", prefix+"-c2"

	must := func(item AgentTool) *AgentTool {
		t.Helper()
		out, err := d.UpsertAgentTool(ctx, item)
		if err != nil {
			t.Fatalf("upsert %s: %v", item.Name, err)
		}
		return out
	}
	// g-only: global only.
	must(AgentTool{Scope: "global", Name: prefix + "-gonly", Command: "/bin/true", Enabled: true})
	// p-over-g: project p1 shadows global.
	must(AgentTool{Scope: "global", Name: prefix + "-pover", Command: "/bin/global", Enabled: true})
	must(AgentTool{Scope: "project", ProjectID: p1, Name: prefix + "-pover", Command: "/bin/project", Enabled: true})
	// s-over-g: session chat c1 shadows global.
	must(AgentTool{Scope: "global", Name: prefix + "-sover", Command: "/bin/global", Enabled: true})
	must(AgentTool{Scope: "session", ConversationID: c1, Name: prefix + "-sover", Command: "/bin/session", Enabled: true})
	// sess-task: session row keyed on the task shadows global for that task.
	must(AgentTool{Scope: "global", Name: prefix + "-stask", Command: "/bin/global", Enabled: true})
	must(AgentTool{Scope: "session", ProjectID: p1, Name: prefix + "-stask", Command: "/bin/session-task", Enabled: true})
	// disabled-session: disabled session row is skipped, global still resolves.
	must(AgentTool{Scope: "global", Name: prefix + "-dsess", Command: "/bin/global", Enabled: true})
	must(AgentTool{Scope: "session", ConversationID: c1, Name: prefix + "-dsess", Command: "/bin/session", Enabled: false})
	// disabled-only: only a disabled project row exists.
	must(AgentTool{Scope: "project", ProjectID: p1, Name: prefix + "-donly", Command: "/bin/project", Enabled: false})

	check := func(projectID, conversationID, name, wantCommand string) {
		t.Helper()
		got, err := d.ResolveAgentTool(ctx, projectID, conversationID, name)
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		if wantCommand == "" {
			if got != nil {
				t.Fatalf("resolve %s (%s/%s): want nil, got %+v", name, projectID, conversationID, got)
			}
			return
		}
		if got == nil || got.Command != wantCommand {
			t.Fatalf("resolve %s (%s/%s): got %+v, want command %s", name, projectID, conversationID, got, wantCommand)
		}
	}
	check(p1, "", prefix+"-gonly", "/bin/true")
	check("", c1, prefix+"-gonly", "/bin/true")
	check("", "", prefix+"-gonly", "/bin/true")
	check(p1, "", prefix+"-pover", "/bin/project")
	check(p2, "", prefix+"-pover", "/bin/global")
	check("", c1, prefix+"-sover", "/bin/session")
	check("", c2, prefix+"-sover", "/bin/global")
	check(p1, "", prefix+"-stask", "/bin/session-task")
	check(p2, "", prefix+"-stask", "/bin/global")
	check("", c1, prefix+"-dsess", "/bin/global")
	check(p1, "", prefix+"-donly", "")
	check("", c1, prefix+"-donly", "")
	check(p1, "", prefix+"-missing", "")
	if got, err := d.ResolveAgentTool(ctx, p1, "", ""); err != nil || got != nil {
		t.Fatalf("empty name resolve: %+v err=%v", got, err)
	}
	// GetAgentToolByName keeps precedence regardless of enabled and finds disabled rows.
	if got, _ := d.GetAgentToolByName(ctx, "", "", c1, prefix+"-dsess"); got == nil || got.Enabled || got.Command != "/bin/session" {
		t.Fatalf("GetAgentToolByName disabled session: %+v", got)
	}
	if got, _ := d.GetAgentToolByName(ctx, "", p1, "", prefix+"-donly"); got == nil || got.Command != "/bin/project" || got.Enabled {
		t.Fatalf("GetAgentToolByName disabled project: %+v", got)
	}
	if got, _ := d.GetAgentToolByName(ctx, "", p1, "", prefix+"-gonly"); got == nil || got.Command != "/bin/true" {
		t.Fatalf("GetAgentToolByName global fallback: %+v", got)
	}

	// ListAgentTools for a task context: session rows + project p1 + global; no p2/c1 rows.
	listed, err := d.ListAgentTools(ctx, "", p1, "")
	if err != nil {
		t.Fatalf("ListAgentTools task: %v", err)
	}
	names := map[string]AgentTool{}
	for _, item := range listed {
		names[item.Name] = item
	}
	for _, want := range []string{prefix + "-gonly", prefix + "-pover", prefix + "-stask", prefix + "-dsess", prefix + "-donly"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("task list missing %s", want)
		}
	}
	// The chat-session row for "sover" is invisible from the task context; only its
	// global sibling is visible. ListAgentTools returns both rows when a same-name
	// project/session row shadows a global one (the shadowed global row stays
	// visible for diagnostics), so check by scope rather than by name alone.
	firstIdx := func(name, scope string) int {
		for i, item := range listed {
			if item.Name == name && item.Scope == scope {
				return i
			}
		}
		return -1
	}
	if firstIdx(prefix+"-sover", AgentToolScopeSession) >= 0 || firstIdx(prefix+"-sover", AgentToolScopeGlobal) < 0 {
		t.Fatalf("task list visibility wrong for sover (want global only): %v", listed)
	}
	if firstIdx(prefix+"-sover", AgentToolScopeGlobal) >= 0 && names[prefix+"-sover"].Command == "/bin/session" {
		t.Fatalf("chat session command leaked into task list: %+v", names[prefix+"-sover"])
	}
	if firstIdx(prefix+"-stask", AgentToolScopeSession) >= 0 && names[prefix+"-stask"].Command != "/bin/global" {
		t.Fatalf("shadowed global row should be returned too: %+v", names[prefix+"-stask"])
	}
	// Ordering: session rows before project before global.
	sessIdx, projIdx, globIdx := firstIdx(prefix+"-stask", AgentToolScopeSession), firstIdx(prefix+"-pover", AgentToolScopeProject), firstIdx(prefix+"-gonly", AgentToolScopeGlobal)
	if sessIdx < 0 || projIdx < 0 || globIdx < 0 || !(sessIdx < projIdx && projIdx < globIdx) {
		t.Fatalf("ListAgentTools ordering wrong: %v", listed)
	}

	// ListAgentTools for a chat context: chat session rows + global only.
	chatListed, err := d.ListAgentTools(ctx, "", "", c1)
	if err != nil {
		t.Fatalf("ListAgentTools chat: %v", err)
	}
	chatSeen := map[string]bool{}
	for _, item := range chatListed {
		chatSeen[item.Name+"|"+item.Scope] = true
		if item.Scope == AgentToolScopeProject || (item.Scope == AgentToolScopeSession && item.ProjectID != "") {
			t.Fatalf("chat list leaked task-scoped row: %+v", item)
		}
	}
	for _, want := range []string{prefix + "-sover|session", prefix + "-dsess|session", prefix + "-gonly|global"} {
		if !chatSeen[want] {
			t.Fatalf("chat list missing %s: %v", want, chatSeen)
		}
	}
	if chatSeen[prefix+"-donly|project"] || chatSeen[prefix+"-pover|project"] || chatSeen[prefix+"-stask|project"] {
		t.Fatalf("chat list leaked project rows: %v", chatSeen)
	}
}

func TestAgentToolRegistryPaths(t *testing.T) {
	d, prefix := agentToolTestDB(t)
	ctx := context.Background()
	p1, p2 := prefix+"-p1", prefix+"-p2"
	c1 := prefix + "-c1"
	base := "/opt/" + prefix
	g, p, s, c, p2p, dup := base+"/g", base+"/p", base+"/s", base+"/c", base+"/p2", base+"/dup"

	mustPath := func(item AgentToolPath) *AgentToolPath {
		t.Helper()
		out, err := d.UpsertAgentPath(ctx, item)
		if err != nil {
			t.Fatalf("upsert path %s: %v", item.Path, err)
		}
		return out
	}
	pg := mustPath(AgentToolPath{Scope: "global", Path: g})
	pp := mustPath(AgentToolPath{Scope: "project", ProjectID: p1, ConversationID: c1, Path: p})
	if pp.ConversationID != "" {
		t.Fatalf("project path must drop conversation: %+v", pp)
	}
	ps := mustPath(AgentToolPath{Scope: "session", ProjectID: p1, Path: s})
	pc := mustPath(AgentToolPath{Scope: "session", ConversationID: c1, Path: c})
	mustPath(AgentToolPath{Scope: "project", ProjectID: p2, Path: p2p})
	// Same directory in project p3 and global → ResolveOrderedPaths must dedup.
	p3 := prefix + "-p3"
	mustPath(AgentToolPath{Scope: "project", ProjectID: p3, Path: dup})
	mustPath(AgentToolPath{Scope: "global", Path: dup})
	// Touch the original global row so global ordering is deterministic: newly
	// updated rows sort first (g before dup).
	mustPath(AgentToolPath{Scope: "global", Path: g})

	// Idempotent upsert: same scope key + path returns the same row.
	again := mustPath(AgentToolPath{Scope: "global", Path: g})
	if again.ID != pg.ID {
		t.Fatalf("path upsert not idempotent: got %d want %d", again.ID, pg.ID)
	}

	// Validation errors.
	bad := []AgentToolPath{
		{Scope: "project", Path: base + "/x"},              // project missing
		{Scope: "session", Path: base + "/x"},              // session missing context
		{Scope: "global", Path: "relative/dir"},            // relative
		{Scope: "global", Path: base + "/../escape"},       // ..
		{Scope: "global", Path: "/"},                       // root
		{Scope: "global", Path: ""},                        // empty
		{Scope: "bogus", Path: base + "/x", ProjectID: p1}, // bad scope
	}
	for i, item := range bad {
		if _, err := d.UpsertAgentPath(ctx, item); err == nil {
			t.Fatalf("bad path case %d accepted: %+v", i, item)
		}
	}

	// Task context ordering: session -> project -> global (dedup inside).
	ordered, err := d.ResolveOrderedPaths(ctx, p1, "")
	if err != nil {
		t.Fatalf("ResolveOrderedPaths task: %v", err)
	}
	want := []string{s, p, g, dup}
	if len(ordered) != len(want) {
		t.Fatalf("ordered paths = %v, want %v", ordered, want)
	}
	for i := range want {
		if ordered[i] != want[i] {
			t.Fatalf("ordered paths = %v, want %v", ordered, want)
		}
	}
	dedupOrdered, err := d.ResolveOrderedPaths(ctx, p3, "")
	if err != nil {
		t.Fatalf("ResolveOrderedPaths dedup: %v", err)
	}
	if len(dedupOrdered) != 2 || dedupOrdered[0] != dup || dedupOrdered[1] != g {
		t.Fatalf("dedup paths = %v, want [%s %s]", dedupOrdered, dup, g)
	}
	// Chat context: chat session dir then global dirs (no project dirs).
	chatOrdered, err := d.ResolveOrderedPaths(ctx, "", c1)
	if err != nil {
		t.Fatalf("ResolveOrderedPaths chat: %v", err)
	}
	if len(chatOrdered) == 0 || chatOrdered[0] != c {
		t.Fatalf("chat paths must start with session dir: %v", chatOrdered)
	}
	seen := map[string]bool{}
	for _, dir := range chatOrdered {
		seen[dir] = true
	}
	for _, dir := range []string{c, g, dup} {
		if !seen[dir] {
			t.Fatalf("chat paths missing %s: %v", dir, chatOrdered)
		}
	}
	for _, dir := range []string{p, s, p2p} {
		if seen[dir] {
			t.Fatalf("chat paths leaked %s: %v", dir, chatOrdered)
		}
	}
	// No context: global rows only.
	globOnly, err := d.ResolveOrderedPaths(ctx, "", "")
	if err != nil {
		t.Fatalf("ResolveOrderedPaths global: %v", err)
	}
	for _, dir := range globOnly {
		if dir != g && dir != dup {
			t.Fatalf("no-context paths must be global only: %v", globOnly)
		}
	}

	// ListAgentPaths for p1: session, project, global rows in order.
	listed, err := d.ListAgentPaths(ctx, "", p1, "")
	if err != nil {
		t.Fatalf("ListAgentPaths: %v", err)
	}
	paths := make([]string, 0, len(listed))
	for _, item := range listed {
		paths = append(paths, item.Path)
	}
	wantList := []string{s, p, g, dup}
	if len(paths) != len(wantList) {
		t.Fatalf("ListAgentPaths = %v, want %v", paths, wantList)
	}
	for i := range wantList {
		if paths[i] != wantList[i] {
			t.Fatalf("ListAgentPaths = %v, want %v", paths, wantList)
		}
	}

	allPaths, err := d.ListAllAgentPaths(ctx, "")
	if err != nil {
		t.Fatalf("ListAllAgentPaths: %v", err)
	}
	allSeen := map[string]bool{}
	for _, item := range allPaths {
		allSeen[item.Path] = true
	}
	for _, dir := range []string{g, p, s, c, p2p, dup} {
		if !allSeen[dir] {
			t.Fatalf("ListAllAgentPaths missing %s", dir)
		}
	}

	// GetAgentToolPath / DeleteAgentPath.
	if got, err := d.GetAgentToolPath(ctx, pp.ID); err != nil || got == nil || got.Path != p {
		t.Fatalf("GetAgentToolPath: %+v err=%v", got, err)
	}
	if got, err := d.GetAgentToolPath(ctx, 999999999); err != nil || got != nil {
		t.Fatalf("missing GetAgentToolPath: %+v err=%v", got, err)
	}
	if ok, err := d.DeleteAgentPath(ctx, pp.ID); err != nil || !ok {
		t.Fatalf("DeleteAgentPath: ok=%v err=%v", ok, err)
	}
	if ok, err := d.DeleteAgentPath(ctx, pp.ID); err != nil || ok {
		t.Fatalf("second DeleteAgentPath: ok=%v err=%v", ok, err)
	}
	if got, _ := d.GetAgentToolPath(ctx, pp.ID); got != nil {
		t.Fatalf("path row survived delete: %+v", got)
	}
	if ok, err := d.DeleteAgentPath(ctx, pc.ID); err != nil || !ok {
		t.Fatalf("DeleteAgentPath chat: ok=%v err=%v", ok, err)
	}
	if ok, err := d.DeleteAgentPath(ctx, ps.ID); err != nil || !ok {
		t.Fatalf("DeleteAgentPath session: ok=%v err=%v", ok, err)
	}
}
