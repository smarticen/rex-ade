package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLifecycle(testingContext *testing.T) {
	agent := Agent{Phase: "ready"}
	for _, phase := range []string{"accepted", "working", "blocked", "working", "completed"} {
		if err := agent.Transition(phase, "details"); err != nil {
			testingContext.Fatal(err)
		}
	}
	if agent.Transition("working", "") == nil || agent.Result != "details" {
		testingContext.Fatal("lost terminal result")
	}
}

func TestLegacyRegistryAndTaskLookup(t *testing.T) {
	dir := t.TempDir()
	// Legacy registry.json without Tasks field must load cleanly.
	legacy := `{"Agents":{},"Sessions":{"/repo":"ses-1"},"Messages":[],"Results":[]}`
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := Open(dir)
	if err != nil {
		t.Fatalf("Open legacy failed: %v", err)
	}
	defer reg.Close()
	if reg.Tasks == nil {
		t.Fatal("expected initialized Tasks map")
	}

	now := time.Now().UTC()
	reg.Tasks["feat-auth"] = &Task{
		ID: "feat-auth", Name: "auth-fix", Project: "app-123", Root: "/repo",
		SessionID: "ses-1", WindowID: "win-10", Status: TaskStatusClosed,
		UpdatedAt: now,
		Panes: []TaskPane{
			{Order: 2, Alias: "@reviewer", Member: "reviewer", Harness: "codex", Closed: true},
			{Order: 1, Alias: "@coder", Member: "coder", Harness: "claude", AgentSessionID: "uuid-1"},
			{Order: 0, Alias: "@architect", Member: "architect", Lead: true, Harness: "codex", AgentSessionID: "codex-1"},
		},
	}
	reg.Tasks["feat-billing"] = &Task{
		ID: "feat-billing", Name: "billing", Project: "app-123", Root: "/repo",
		SessionID: "ses-1", WindowID: "win-11", Status: TaskStatusActive,
		UpdatedAt: now.Add(time.Minute),
	}

	if id := reg.NextTaskID("feat-auth"); id != "feat-auth-2" {
		t.Fatalf("NextTaskID = %q, want feat-auth-2", id)
	}
	if task, err := reg.FindTask("feat-auth"); err != nil || task.ID != "feat-auth" {
		t.Fatalf("FindTask exact ID failed: %v %v", task, err)
	}
	if task, err := reg.FindTask("AUTH-FIX"); err != nil || task.ID != "feat-auth" {
		t.Fatalf("FindTask case-insensitive name failed: %v %v", task, err)
	}
	if task, err := reg.FindTask("win-10"); err != nil || task.ID != "feat-auth" {
		t.Fatalf("FindTask window ID failed: %v %v", task, err)
	}
	if _, err := reg.FindTask("feat-"); err == nil {
		// Note: feat-billing is active so ambiguity prefers active; let's check both closed case separately.
	}
	reg.Tasks["feat-billing"].Status = TaskStatusClosed
	if _, err := reg.FindTask("feat-"); err == nil {
		t.Fatal("expected ambiguous prefix error when both tasks are closed")
	}

	auth := reg.Tasks["feat-auth"]
	alive := auth.ResumablePanes(false)
	if len(alive) != 2 || alive[0].Alias != "@architect" || alive[1].Alias != "@coder" {
		t.Fatalf("ResumablePanes(false) = %+v", alive)
	}
	all := auth.ResumablePanes(true)
	if len(all) != 3 || all[2].Alias != "@reviewer" {
		t.Fatalf("ResumablePanes(true) = %+v", all)
	}
	linked, total := auth.LinkedSessionCount()
	if linked != 2 || total != 2 {
		t.Fatalf("LinkedSessionCount = (%d,%d), want (2,2)", linked, total)
	}
}

func TestBindAgentSession(t *testing.T) {
	dir := t.TempDir()
	reg, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg.Agents["blk-1"] = &Agent{
		Block: "blk-1", Session: "ses-1", Window: "win-1", Alias: "@architect",
		Project: "p1", Root: "/repo", Task: "t1", TaskID: "t1", Lead: true, Harness: "codex",
		Phase: "ready", Updated: now,
	}
	reg.Agents["blk-rel"] = &Agent{
		Block: "blk-rel", Session: "ses-1", Window: "win-1", Alias: "@old",
		Project: "p1", Root: "/repo", Task: "t1", TaskID: "t1", Released: true, Harness: "codex",
		Phase: "completed", Updated: now,
	}
	reg.Tasks["t1"] = &Task{
		ID: "t1", Project: "p1", Root: "/repo", SessionID: "ses-1", WindowID: "win-1",
		Status: TaskStatusActive, CreatedAt: now, UpdatedAt: now,
		Panes: []TaskPane{{Order: 0, Alias: "@architect", Lead: true, Harness: "codex", BlockID: "blk-1"}},
	}
	if err := reg.Save(); err != nil {
		reg.Close()
		t.Fatal(err)
	}
	reg.Close()

	// Unknown and released blocks are ignored cleanly.
	if ok, err := BindAgentSession(dir, "missing", "sid-x"); err != nil || ok {
		t.Fatalf("expected no-op for missing block, got (%v, %v)", ok, err)
	}
	if ok, err := BindAgentSession(dir, "blk-rel", "sid-x"); err != nil || ok {
		t.Fatalf("expected no-op for released block, got (%v, %v)", ok, err)
	}

	// First bind updates both Agent and TaskPane.
	if ok, err := BindAgentSession(dir, "blk-1", "codex-thread-123"); err != nil || !ok {
		t.Fatalf("expected bind to succeed, got (%v, %v)", ok, err)
	}
	// Second bind with identical ID is an idempotent no-op.
	if ok, err := BindAgentSession(dir, "blk-1", "codex-thread-123"); err != nil || ok {
		t.Fatalf("expected idempotent no-op, got (%v, %v)", ok, err)
	}

	reg, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if reg.Agents["blk-1"].AgentSessionID != "codex-thread-123" || reg.Tasks["t1"].Panes[0].AgentSessionID != "codex-thread-123" {
		t.Fatalf("expected bound session ID on both agent and pane, got agent=%q pane=%q",
			reg.Agents["blk-1"].AgentSessionID, reg.Tasks["t1"].Panes[0].AgentSessionID)
	}
}

