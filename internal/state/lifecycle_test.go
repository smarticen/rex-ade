package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func taskRegistry() (*Registry, *Task) {
	task := &Task{ID: "one", Name: "Task", SessionID: "s", WindowID: "w", Root: "/p", Status: TaskStatusActive,
		Layout: TaskLayout{ShowBoard: true, BoardBlock: "board"},
		Panes: []TaskPane{
			{Lead: true, Alias: "@lead", BlockID: "a", PaneToken: "token-a", Harness: "codex"},
			{Order: 1, Alias: "@peer", BlockID: "b", PaneToken: "token-b", Harness: "claude"},
		}}
	reg := &Registry{Tasks: map[string]*Task{task.ID: task}, Agents: map[string]*Agent{}, Sessions: map[string]string{}}
	for _, p := range task.Panes {
		reg.Agents[p.BlockID] = &Agent{TaskID: task.ID, Root: task.Root, Session: task.SessionID, Window: task.WindowID,
			Alias: p.Alias, Block: p.BlockID, PaneToken: p.PaneToken, Harness: p.Harness, Lead: p.Lead}
	}
	reg.Agents["a"].BoardBlock = "board"
	return reg, task
}

func TestObserveTabDistinguishesCloseFromStaleReads(t *testing.T) {
	reg, task := taskRegistry()
	now := time.Now().UTC()
	before := task.Clone()
	live := map[string]bool{"a": true, "b": true, "board": true}
	if task.NeedsObservation(live) || reg.ObserveTab(before, live, now) {
		t.Fatal("unchanged layout was rewritten")
	}
	delete(live, "b")
	delete(live, "board")
	if !task.NeedsObservation(live) || !reg.ObserveTab(before, live, now) {
		t.Fatal("missed individual closures")
	}
	if !task.Panes[1].Closed || task.Layout.ShowBoard || !reg.Agents["b"].Released || reg.Agents["a"].BoardBlock != "" {
		t.Fatal(task)
	}
	if reg.ObserveTab(before, nil, now) {
		t.Fatal("late response closed a changed tab")
	}
	if !reg.ObserveTab(task.Clone(), nil, now) {
		t.Fatal("missed whole-tab closure")
	}
	if task.Status != TaskStatusClosed || !reg.Agents["a"].Released || task.Panes[0].Closed || !task.ClosedAt.Equal(now) {
		t.Fatal(task)
	}
	if got := task.ResumablePanes(false); len(got) != 1 || !got[0].Lead {
		t.Fatal(got)
	}
	if got := task.ResumablePanes(true); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestTaskOwnershipAndStableSelection(t *testing.T) {
	reg, task := taskRegistry()
	outsider := &Agent{TaskID: "other", Session: task.SessionID, Window: task.WindowID, Root: task.Root}
	reg.Agents["other"] = outsider
	reg.ReleaseTask(task)
	if outsider.Released || task.Owns(outsider) {
		t.Fatal("wrong task released")
	}
	delete(reg.Tasks, task.ID)
	reg.Tasks["one-more"] = &Task{ID: "one-more"}
	if _, err := reg.FindTask(ExactTask("one")); err == nil {
		t.Fatal("stale selection matched prefix")
	}
	if candidate, err := reg.FindTask("one"); err != nil || candidate.ID != "one-more" {
		t.Fatal(candidate, err)
	}
	reg.Messages = []Message{{TaskID: "one-2"}}
	if id := reg.NextTaskID("one"); id != "one-3" {
		t.Fatal("reused deleted task or chat history", id)
	}
}

func TestRestoreRequiresLeadAndUniqueAliases(t *testing.T) {
	_, task := taskRegistry()
	task.Panes[0].Closed = true
	old := task.Panes[1]
	old.Closed = true
	old.BlockID = "old"
	task.Panes = append(task.Panes, old)
	for _, all := range []bool{false, true} {
		panes := task.ResumablePanes(all)
		if len(panes) != 2 || !panes[0].Lead || panes[1].BlockID != "b" {
			t.Fatal(panes)
		}
	}
	task.UpsertPane(TaskPane{Order: 4, BlockID: "new", Alias: "@peer"})
	if len(task.Panes) != 2 || task.Panes[1].Order != 1 || task.Panes[1].BlockID != "new" {
		t.Fatal(task.Panes)
	}
}

func TestLateDiscoveryDoesNotOverwriteReboundPane(t *testing.T) {
	reg, task := taskRegistry()
	before := task.Clone()
	task.Panes[0].PaneToken = "new"
	if reg.BindDiscovered(task.ID, before.Panes[0], "other-thread") || task.SameLayout(before) {
		t.Fatal("late token was accepted")
	}
	if !reg.BindDiscovered(task.ID, task.Panes[0], "current") || reg.BindDiscovered(task.ID, task.Panes[0], "other-thread") {
		t.Fatal("expected a single link")
	}
	if got := reg.Agents["a"].AgentSessionID; got != "current" {
		t.Fatal(got)
	}
}

func TestEnvBindingIgnoresUnrelatedAndForeignPanes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	if ok, err := BindAgentSession(root, "user", "sid"); ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("normal tab created state", err)
	}
	fixture, task := taskRegistry()
	if err := Update(root, func(reg *Registry) error {
		reg.Agents, reg.Tasks = fixture.Agents, fixture.Tasks
		task.Panes[1].AgentSessionID = "taken"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ block, id string }{{"b", "env-codex"}, {"a", "taken"}} {
		if ok, err := BindAgentSession(root, tc.block, tc.id); err != nil || ok {
			t.Fatal(tc, ok, err)
		}
	}
}

func TestSnapshotIsolationAndMalformedState(t *testing.T) {
	root := t.TempDir()
	reg, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	reg.Sessions["key"] = "uncommitted"
	snap, err := Snapshot(root)
	if err != nil || len(snap.Sessions) > 0 || snap.Save() == nil {
		t.Fatal(snap, err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	reg.Close()
	if reg.Save() == nil {
		t.Fatal("saved a closed transaction")
	}
	for _, bad := range []string{"null", "{}", "{", `{"Agents":{},"Sessions":{},"Tasks":{"t":null}}`,
		`{"Agents":{},"Sessions":{},"Tasks":{"t":{"id":"other","status":"active"}}}`,
		`{"Agents":{},"Sessions":{},"Tasks":{"t":{"id":"t","status":"bogus"}}}`} {
		if err := os.WriteFile(filepath.Join(root, "registry.json"), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Snapshot(root); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestOpenContextCancelsBlockedWriter(t *testing.T) {
	root := t.TempDir()
	r, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		reg, err := OpenContext(ctx, root)
		if reg != nil {
			reg.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked writer ignored cancellation")
	}
}
