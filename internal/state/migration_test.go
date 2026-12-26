package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func oldLead(block, window, name string, at time.Time, released bool) *Agent {
	return &Agent{Block: block, Alias: "@lead", Session: "session", Window: window, Task: name, Lead: true, Project: "project", Root: "/project", Harness: "codex", Updated: at, Released: released}
}

func oldPeer(lead *Agent, id string) *Agent {
	peer := *lead
	peer.Block, peer.Alias, peer.Lead = id, "@"+id, false
	return &peer
}

func legacyRegistry(agents ...*Agent) *Registry {
	reg := &Registry{Agents: map[string]*Agent{}, Sessions: map[string]string{}, Tasks: map[string]*Task{}}
	for _, a := range agents {
		reg.Agents[a.Block] = a
	}
	return reg
}

func TestLegacyUpgradeStableUntilAndAfterCommit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.json")
	now := time.Unix(100, 0).UTC()
	first := oldLead("a", "one", "auth", now, false)
	second := oldLead("b", "two", "auth", now, false)
	closed := oldLead("c", "three", "auth", now.Add(time.Hour), true)
	named := oldLead("d", "four", "auth-2", now, false)
	delegated := oldPeer(second, "delegate")
	delegated.Parent, delegated.Assignment = "b", "one shot"
	peer := oldPeer(second, "dev")
	peer.ReviewOnly = true
	removed := oldPeer(first, "gone")
	removed.Released = true
	reg := legacyRegistry(second, closed, first, named, oldPeer(first, "z"), oldPeer(first, "x"), peer, delegated, removed)
	reg.Messages = []Message{{ID: "history", TaskID: "auth-3"}, {ID: "to", ToBlock: "dev"}, {ID: "from", FromBlock: "b", ToBlock: "missing"}}
	reg.Results = []Agent{{TaskID: "auth-4"}, *peer}
	if err := Write(path, reg); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	check := func(r *Registry) {
		t.Helper()
		if len(r.Tasks) != 4 {
			t.Fatalf("tasks: %+v", r.Tasks)
		}
		for block, id := range map[string]string{"a": "auth", "z": "auth", "gone": "auth", "d": "auth-2", "b": "auth-5", "dev": "auth-5", "delegate": "auth-5", "c": "auth-6"} {
			if r.Agents[block].TaskID != id || r.Tasks[id] == nil {
				t.Fatalf("mapping %s should be %s, got %+v", block, id, r.Agents[block])
			}
		}
		if got := r.NextTaskID("auth"); got != "auth-7" {
			t.Fatalf("next id %q", got)
		}
		one, two, three := r.Tasks["auth"], r.Tasks["auth-5"], r.Tasks["auth-6"]
		if len(one.Panes) != 4 || one.Panes[0].BlockID != "a" || one.Panes[1].BlockID != "gone" || !one.Panes[1].Closed || one.Panes[2].BlockID != "x" || one.Panes[3].BlockID != "z" {
			t.Fatalf("unstable pane order: %+v", one.Panes)
		}
		if len(two.Panes) != 2 || !two.Panes[1].ReviewOnly || two.Panes[1].WorkDir != "/project" || three.Status != TaskStatusClosed || three.Panes[0].Closed {
			t.Fatalf("incorrect active or closed panes: %+v, %+v", two, three)
		}
		if r.Messages[0].TaskID != "auth-3" || r.Messages[1].TaskID != two.ID || r.Messages[2].TaskID != two.ID || r.Results[1].TaskID != two.ID {
			t.Fatalf("history mismatch: %+v, %+v", r.Messages, r.Results)
		}
	}
	var expected []byte
	for i := range 12 {
		r, err := Snapshot(dir)
		if err != nil || !r.HasMigration() {
			t.Fatal(err, r)
		}
		check(r)
		got, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 && !bytes.Equal(expected, got) {
			t.Fatal("map iteration changed migration")
		}
		expected = got
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, before) {
		t.Fatal("a reader wrote to disk", err)
	}
	writer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if !writer.HasMigration() {
		t.Fatal("writer skipped migration")
	}
	check(writer)
	if err := writer.Save(); err != nil || writer.HasMigration() {
		t.Fatal(err)
	}
	writer.Close()
	again, err := Snapshot(dir)
	if err != nil || again.HasMigration() {
		t.Fatal("migration repeated", err)
	}
	check(again)
	if got, _ := json.Marshal(again); !bytes.Equal(got, expected) {
		t.Fatal("round trip changed imported state")
	}
}

func TestLegacyReusedTabAndReservedHistory(t *testing.T) {
	now := time.Now().UTC()
	active := oldLead("current", "shared", "refactor", now, false)
	previous := oldLead("previous", "shared", "refactor", now.Add(-time.Hour), true)
	other := oldLead("other", "shared", "another", now, false)
	prevDev := oldPeer(previous, "old-dev")
	dev := oldPeer(active, "dev")
	reg := legacyRegistry(previous, active, other, prevDev, dev)
	reg.Messages = []Message{{TaskID: "refactor", ToBlock: "deleted"}}
	reg.Results = []Agent{{Task: "refactor-2", Block: "removed"}}
	if !reg.migrateLegacy() || active.TaskID != "refactor-3" || previous.TaskID != "refactor-4" ||
		prevDev.TaskID != previous.TaskID || dev.TaskID != active.TaskID || other.TaskID != "another" {
		t.Fatalf("mixed generations or reused history: %v %+v %+v", reg.Tasks, dev, prevDev)
	}
	if len(reg.Tasks[active.TaskID].Panes) != 2 || len(reg.Tasks[previous.TaskID].Panes) != 2 || len(reg.Tasks[other.TaskID].Panes) != 1 || reg.migrateLegacy() {
		t.Fatal("import was not idempotent")
	}
}

func TestLegacyAuthoritativePaneAndInactiveStatus(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	old := oldLead("old", "shared", "foo", now, true)
	fresh := oldLead("new", "shared", "foo", now, false)
	reg := legacyRegistry(old, fresh)
	original := TaskPane{BlockID: old.Block, Alias: "@lead", Lead: true, Closed: true, AgentSessionID: "saved", ContextFile: "saved.md"}
	reg.Tasks["foo"] = &Task{ID: "foo", Name: "renamed", Status: "inactive", SessionID: old.Session, WindowID: old.Window, Root: old.Root, UpdatedAt: now, Panes: []TaskPane{original}}
	if err := Write(filepath.Join(dir, "registry.json"), reg); err != nil {
		t.Fatal(err)
	}
	r, err := Snapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved := r.Tasks["foo"]
	if saved.Status != TaskStatusClosed || !saved.ClosedAt.Equal(now) || !reflect.DeepEqual(saved.Panes, []TaskPane{original}) || r.Agents["old"].TaskID != "foo" {
		t.Fatalf("existing snapshot overwritten: %+v", saved)
	}
	if r.Agents["new"].Released || r.Agents["new"].TaskID != "foo-2" || r.FindTaskByWindow("session", "shared") != r.Tasks["foo-2"] {
		t.Fatalf("new generation released or merged: %+v", r.Agents["new"])
	}
}

func TestFindTaskByWindowIsStable(t *testing.T) {
	r := legacyRegistry()
	now := time.Now().UTC()
	for _, id := range []string{"b", "a", "c", "another"} {
		r.Tasks[id] = &Task{ID: id, WindowID: "w", SessionID: "s", UpdatedAt: now, Status: TaskStatusActive}
	}
	r.Tasks["another"].SessionID = "elsewhere"
	r.Tasks["another"].UpdatedAt = now.Add(2 * time.Hour)
	r.Tasks["c"].Status = TaskStatusClosed
	r.Tasks["c"].UpdatedAt = now.Add(time.Hour)
	for range 100 {
		if got := r.FindTaskByWindow("s", "w"); got.ID != "a" {
			t.Fatal(got)
		}
	}
	r.Tasks["b"].UpdatedAt = now.Add(time.Minute)
	if r.FindTaskByWindow("s", "w").ID != "b" || r.FindTaskByWindow("", "w").ID != "another" || r.FindTaskByWindow("s", "") != nil {
		t.Fatal("incorrect window preference")
	}
	r.Tasks["a"].Status, r.Tasks["b"].Status = TaskStatusClosed, TaskStatusClosed
	if got := r.FindTaskByWindow("s", "w"); got.ID != "c" {
		t.Fatal(got)
	}
}

func TestRestorablePaneCountsAndAliases(t *testing.T) {
	task := &Task{Status: TaskStatusClosed, Panes: []TaskPane{
		{Alias: "@Lead", Lead: true, Closed: true, AgentSessionID: "x"},
		{Alias: "@Σ", Closed: true, AgentSessionID: "old"},
		{Alias: "@ς", BlockID: "worker"},
		{Alias: "@retired", Closed: true, AgentSessionID: "y"},
	}}
	if panes := task.ResumablePanes(true); len(panes) != 3 || !panes[0].Lead || panes[1].BlockID != "worker" {
		t.Fatal(panes)
	}
	for _, status := range []string{TaskStatusClosed, TaskStatusArchived} {
		task.Status = status
		if linked, n := task.LinkedSessionCount(); linked != 1 || n != 2 || task.ActivePaneCount() != 2 {
			t.Fatalf("restore counts %d/%d", linked, n)
		}
	}
	task.Status = TaskStatusActive
	if linked, n := task.LinkedSessionCount(); linked != 0 || n != 1 || task.ActivePaneCount() != 1 {
		t.Fatalf("live counts %d/%d", linked, n)
	}
	task.UpsertPane(TaskPane{Alias: "@σ", BlockID: "replacement"})
	if len(task.Panes) != 3 || task.Panes[1].BlockID != "replacement" {
		t.Fatal(task.Panes)
	}
}

func TestLegacyReuseRequiresConsistentPaneIdentity(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name   string
		change func(*Agent)
	}{
		{"project", func(a *Agent) { a.Project = "other" }},
		{"slug", func(a *Agent) { a.Task = "other" }},
		{"alias", func(a *Agent) { a.Alias = "@other" }},
		{"token", func(a *Agent) { a.PaneToken = "new" }},
		{"no token", func(a *Agent) { a.PaneToken = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lead := oldLead("new", "w", "api", now, false)
			lead.PaneToken = "old"
			saved := legacyTask("api", lead)
			saved.Status = TaskStatusClosed
			saved.setLegacyPanes([]*Agent{lead})
			tc.change(lead)
			r := legacyRegistry(lead)
			r.Tasks[saved.ID] = saved
			if saved.Owns(lead) {
				t.Fatal("claimed a reused block")
			}
			if !r.migrateLegacy() || lead.Released || lead.TaskID == saved.ID || saved.Owns(lead) {
				t.Fatalf("incorrectly attached lead to previous task: %+v", lead)
			}
			r.ReleaseTask(saved)
			if lead.Released {
				t.Fatal("released a reused block")
			}
		})
	}
}

func TestLegacyOrphansReserveHistoricalIDs(t *testing.T) {
	now := time.Now().UTC()
	active := oldLead("new", "w", "api", now, false)
	other := oldLead("other", "old", "api", now, true)
	orphan := oldPeer(other, "missing-lead")
	result := *other
	result.Block, result.Task = active.Block, "api-2"
	r := legacyRegistry(active, orphan)
	r.Results = []Agent{result}
	if !r.migrateLegacy() || active.TaskID != "api-3" || orphan.TaskID != "" || r.Results[0].TaskID != "" {
		t.Fatalf("orphaned history assigned to wrong task: %+v %+v %+v", active, orphan, r.Results)
	}
	if got := r.NextTaskID("api"); got != "api-4" {
		t.Fatal(got)
	}
}

func TestLegacyAmbiguousTabRequiresParentOrPane(t *testing.T) {
	now := time.Now().UTC()
	a := oldLead("a", "w", "shared", now, false)
	b := oldLead("b", "w", "shared", now, false)
	delegate := oldPeer(b, "delegate")
	delegate.Parent = b.Block
	orphan := oldPeer(a, "orphan")
	r := legacyRegistry(a, b, delegate, orphan)
	if !r.migrateLegacy() || a.TaskID == b.TaskID || delegate.TaskID != b.TaskID || orphan.TaskID != "" {
		t.Fatalf("ambiguous peer or explicit parent resolved incorrectly: %+v %+v", delegate, orphan)
	}
	if r.migrateLegacy() || r.Tasks[a.TaskID].Owns(orphan) || r.Tasks[b.TaskID].Owns(orphan) {
		t.Fatal("second read gave an ambiguous peer an owner")
	}
}

func TestLegacyMessageSlugRequiresAProvenRoute(t *testing.T) {
	now := time.Now().UTC()
	lead := oldLead("lead", "first", "demo", now, false)
	peer := oldPeer(lead, "peer")
	other := oldLead("other", "second", "demo", now, false)
	user := Message{TaskID: "demo", FromAlias: "user", ToBlock: peer.Block, ToAlias: peer.Alias, Status: "queued"}
	sent := user
	sent.FromAlias, sent.FromBlock = lead.Alias, lead.Block
	reg := legacyRegistry(lead, peer, other)
	reg.Messages = []Message{user, sent, user, sent, sent, user, user}
	reg.Messages[2].ToAlias = "@different"
	reg.Messages[3].FromBlock = other.Block
	reg.Messages[4].FromBlock = "missing"
	reg.Messages[5].FromAlias = ""
	reg.Messages[6].TaskID = "unrelated"
	if !reg.migrateLegacy() || peer.TaskID == "" || peer.TaskID != lead.TaskID || peer.TaskID == other.TaskID {
		t.Fatal("incorrect legacy task bindings", reg.Agents)
	}
	for i, msg := range reg.Messages {
		want := "demo"
		if i < 2 {
			want = peer.TaskID
		} else if i == 6 {
			want = "unrelated"
		}
		if msg.TaskID != want {
			t.Errorf("message %d got task %q, want %q", i, msg.TaskID, want)
		}
	}
}

func TestLegacyMessageCannotClaimAnotherTasksHistory(t *testing.T) {
	for _, source := range []string{"task", "agent", "result"} {
		t.Run(source, func(t *testing.T) {
			now := time.Now().UTC()
			lead := oldLead("lead", "first", "demo", now, false)
			old := oldLead("old", "second", "demo", now, true)
			old.TaskID = "demo"
			reg := legacyRegistry(lead)
			switch source {
			case "task":
				reg.Tasks["demo"] = legacyTask("demo", old)
			case "agent":
				reg.Agents[old.Block] = old
			case "result":
				reg.Results = []Agent{*old}
			}
			reg.Messages = []Message{{TaskID: "demo", FromAlias: "user", ToBlock: lead.Block, ToAlias: lead.Alias, Status: "queued"}}
			if !reg.migrateLegacy() || lead.TaskID == "demo" || reg.Messages[0].TaskID != "demo" {
				t.Fatalf("claimed prior history: %+v, %+v", lead, reg.Messages)
			}
		})
	}
}
