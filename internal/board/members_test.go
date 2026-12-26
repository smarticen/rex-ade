package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

type boardClient struct {
	*rex.MockClient
	listErr   error
	extra     []rex.Block
	reads     []string
	onInspect func()
}

func (c *boardClient) ListBlocks(session, window string) ([]rex.Block, error) {
	if c.listErr != nil {
		return nil, c.listErr
	}
	blocks, err := c.MockClient.ListBlocks(session, window)
	return append(blocks, c.extra...), err
}

func (c *boardClient) WithStatus(b rex.Block) rex.Block {
	c.reads = append(c.reads, b.ID)
	return b
}

func (c *boardClient) InspectBlock(id string) (rex.Block, error) {
	b, err := c.MockClient.GetBlock(id)
	if c.onInspect != nil {
		c.onInspect()
	}
	return b, err
}

func mutate(t *testing.T, opts CollectOptions, fn func(*state.Registry)) {
	t.Helper()
	if err := state.Update(opts.Paths.StateDir, func(r *state.Registry) error { fn(r); return nil }); err != nil {
		t.Fatal(err)
	}
}

func boundBoard(t *testing.T) (CollectOptions, *boardClient) {
	t.Helper()
	root := t.TempDir()
	paths := config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	client := &boardClient{MockClient: rex.NewMockClient()}
	opts := CollectOptions{Paths: paths, Root: root, SessionID: "session", WindowID: "window", TaskSlug: "outdated", Client: client, GitBranch: func(string) string { return "main" }}
	mutate(t, opts, func(reg *state.Registry) {
		task := &state.Task{ID: "stable", Name: "Renamed task", Project: "project", Root: root, SessionID: "session", WindowID: "window", Status: state.TaskStatusActive}
		reg.Tasks[task.ID] = task
		for _, id := range []string{"lead", "worker", "foreign"} {
			block := rex.Block{ID: id, Label: "@" + id, WindowID: "window", SessionID: "session", ProgramStatus: rex.StatusIdle}
			if id == "foreign" {
				block.WindowID = "other"
			}
			client.Blocks[id] = block
			agent := &state.Agent{Block: id, Alias: block.Label, Root: root, Project: "project", Window: block.WindowID, Session: "session", Lead: id == "lead", TaskID: "stable", PaneToken: "token-" + id, Harness: "codex", Phase: "ready"}
			reg.Agents[id] = agent
			if id == "foreign" {
				agent.TaskID = "other"
				continue
			}
			task.Panes = append(task.Panes, state.TaskPane{Alias: agent.Alias, BlockID: id, PaneToken: agent.PaneToken, Lead: agent.Lead})
		}
	})
	return opts, client
}

func TestCollectRenamedTaskScopeAndQueuedMessages(t *testing.T) {
	opts, c := boundBoard(t)
	teamFile := opts.Paths.TaskTeamFilePath("project", "stable")
	teamDoc := `---
lead: architect
members:
  architect:
    harness: codex
  worker:
    harness: codex
workflow:
  - "architect -> worker: Delegate"
---
`
	if err := os.WriteFile(teamFile, []byte(teamDoc), 0644); err != nil {
		t.Fatal(err)
	}
	c.Blocks["unmanaged"] = rex.Block{ID: "unmanaged", SessionID: "session", WindowID: "window"}
	mutate(t, opts, func(reg *state.Registry) {
		reg.Messages = []state.Message{
			{TaskID: "stable", FromBlock: "previous", FromAlias: "@lead", ToAlias: "@worker", Body: "history"},
			{TaskID: "other", FromBlock: "foreign", ToBlock: "worker", Body: "wrong task", Status: "queued"},
			{FromBlock: "foreign", Body: "wrong window"},
			{TaskID: "stable", FromBlock: "lead", FromAlias: "@lead", ToBlock: "worker", ToAlias: "@worker", Body: "current", Status: "uncertain"},
		}
	})
	s := Collect(opts)
	if s.TaskSlug != "Renamed task" || s.TeamFile != teamFile || s.TeamScope != "session" || s.ActiveCount != 2 || strings.Join(c.reads, ",") != "lead,worker" {
		t.Fatalf("wrong tab or extra status probes: %+v, %v", s, c.reads)
	}
	if len(s.Recent) != 2 || s.Recent[0].Body != "history" || s.Recent[1].Body != "current" || s.Members[1].Pending != 1 {
		t.Fatalf("incorrect activity or pending count: %+v", s)
	}
	if len(s.Workflow) != 1 || s.Workflow[0].From != "lead" || !s.Workflow[0].Recent || s.Workflow[0].Label != "Delegate" {
		t.Fatalf("workflow lost live aliases: %+v", s.Workflow)
	}
}

func TestFocusRevalidatesAfterRexInspection(t *testing.T) {
	opts, c := boundBoard(t)
	first := Collect(opts).Members[0]
	if err := focusMember(context.Background(), opts, first); err != nil || c.FocusedBlock != "lead" {
		t.Fatalf("focus valid pane: %v, %s", err, c.FocusedBlock)
	}
	for _, reason := range []string{"released", "foreign-window", "foreign-session", "label", "token", "task", "restored", "archived", "pane-closed", "pane-token", "cancelled", "agent-removed"} {
		t.Run(reason, func(t *testing.T) {
			opts, c := boundBoard(t)
			member := Collect(opts).Members[0]
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			block := c.Blocks["lead"]
			switch reason {
			case "foreign-window":
				block.WindowID = "other"
			case "foreign-session":
				block.SessionID = "other"
			case "label":
				block.Label = "@other"
			case "cancelled":
				cancel()
			default:
				c.onInspect = func() {
					mutate(t, opts, func(reg *state.Registry) {
						a, task := reg.Agents["lead"], reg.Tasks["stable"]
						switch reason {
						case "released":
							a.Released = true
						case "token":
							a.PaneToken = "new"
						case "task":
							a.TaskID = "other"
						case "restored":
							task.WindowID = "new-window"
						case "archived":
							task.Status = state.TaskStatusArchived
						case "pane-closed":
							task.Panes[0].Closed = true
						case "pane-token":
							task.Panes[0].PaneToken = "new"
						case "agent-removed":
							delete(reg.Agents, "lead")
						}
					})
				}
			}
			c.Blocks["lead"] = block
			if err := focusMember(ctx, opts, member); err == nil || c.FocusedBlock != "" {
				t.Fatalf("stale focus escaped guard: %v, %s", err, c.FocusedBlock)
			}
		})
	}
}

func TestSyncRequiresVerifiedObservation(t *testing.T) {
	opts, c := boundBoard(t)
	delete(c.Blocks, "worker")
	check := func(status string, closed bool) {
		t.Helper()
		reg, err := state.Snapshot(opts.Paths.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		task := reg.Tasks["stable"]
		if task.Status != status || task.Panes[1].Closed != closed || reg.Agents["worker"].Released != closed {
			t.Fatalf("unexpected observation: %+v", task)
		}
	}
	if s := Collect(opts); s.ActiveCount != 1 {
		t.Fatalf("missing worker still counted: %+v", s)
	}
	check(state.TaskStatusActive, false)
	opts.Sync = true
	c.listErr = errors.New("unavailable")
	s := Collect(opts)
	if !s.Offline || s.ActiveCount != 0 || len(s.Members) != 2 || s.Members[0].Active {
		t.Fatalf("unavailable Rex must show cached members only: %+v", s)
	}
	check(state.TaskStatusActive, false)
	c.listErr = nil
	c.extra = []rex.Block{c.Blocks["foreign"]}
	if s := Collect(opts); !s.Offline {
		t.Fatalf("wrong window treated as observed: %+v", s)
	}
	check(state.TaskStatusActive, false)
	c.extra = nil
	Collect(opts)
	check(state.TaskStatusActive, true)
	delete(c.Blocks, "lead")
	Collect(opts)
	check(state.TaskStatusClosed, true)
}

func TestCollectNeverWaitsForWriterOnAnUnchangedTab(t *testing.T) {
	opts, _ := boundBoard(t)
	opts.Sync = true
	store, err := state.Open(opts.Paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	done := make(chan Snapshot, 1)
	go func() { done <- Collect(opts) }()
	select {
	case s := <-done:
		if s.ActiveCount != 2 {
			t.Fatalf("snapshot: %+v", s)
		}
	case <-time.After(time.Second):
		t.Fatal("reader blocked on the state lock")
	}
}
func TestBroadcastRetainsPendingRecipients(t *testing.T) {
	opts, _ := boundBoard(t)
	mutate(t, opts, func(reg *state.Registry) {
		reg.Messages = []state.Message{{TaskID: "stable", Group: "g", ToBlock: "worker", Status: "uncertain"}, {TaskID: "stable", Group: "g", ToBlock: "other", Status: "submitted"}}
	})
	s := Collect(opts)
	if len(s.Recent) != 1 || s.Recent[0].Status != "uncertain" || s.Recent[0].To != "@all" || s.Members[1].Pending != 1 {
		t.Fatalf("mixed delivery status lost: %+v", s)
	}
}

func TestUnmanagedTabDoesNotInheritCallerTask(t *testing.T) {
	opts, _ := boundBoard(t)
	opts.TaskSlug = "stable"
	opts.WindowID = "unmanaged"
	override := opts.Paths.TaskTeamFilePath(config.ProjectKey(opts.Root), "stable")
	if err := os.WriteFile(override, []byte("---\nlead: secret\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mutate(t, opts, func(reg *state.Registry) {
		reg.Messages = []state.Message{{TaskID: "stable", FromBlock: "lead", Body: "unrelated message"}}
	})
	s := Collect(opts)
	if s.TaskSlug == "stable" || len(s.Recent) != 0 || s.TeamFile == override || s.ActiveCount != 0 {
		t.Fatalf("caller state leaked into a different tab: %+v", s)
	}
}

func TestManagedBoardFollowsBindingAfterLaunch(t *testing.T) {
	opts, _ := boundBoard(t)
	opts.BlockID, opts.TeamFile = "board", filepath.Join(t.TempDir(), "external.md")
	taskPath := opts.Paths.TaskTeamFilePath("project", "stable")
	for _, p := range []string{taskPath, opts.TeamFile} {
		if err := os.WriteFile(p, []byte("---\nlead: lead\nmembers:\n  lead:\n    harness: codex\n---\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mutate(t, opts, func(reg *state.Registry) {
		task := reg.Tasks["stable"]
		task.Layout.BoardBlock, task.TeamFile = opts.BlockID, opts.TeamFile
	})
	if s := Collect(opts); s.TeamFile != opts.TeamFile || s.TeamScope != "session" {
		t.Fatalf("bound external session file: %+v", s)
	}
	if err := os.Remove(opts.TeamFile); err != nil {
		t.Fatal(err)
	}
	if s := Collect(opts); s.TeamFile != taskPath || s.TeamScope != "session" {
		t.Fatalf("missing binding did not resolve like spawn: %+v", s)
	}
	opts.BlockID = "standalone"
	if s := Collect(opts); s.TeamFile != opts.TeamFile || s.TeamSource != "blank" {
		t.Fatalf("standalone --team-file should stay pinned: %+v", s)
	}
}

func TestLiveLaunchSettingsSurviveRosterEdits(t *testing.T) {
	opts, _ := boundBoard(t)
	roster := `---
lead: lead
members:
  lead:
    harness: codex
    repo: api
    permission: readonly
    readonly: true
  worker:
    harness: codex
    repo: web
---
`
	if err := os.WriteFile(opts.Paths.TaskTeamFilePath("project", "stable"), []byte(roster), 0600); err != nil {
		t.Fatal(err)
	}
	mutate(t, opts, func(reg *state.Registry) {
		reg.Agents["lead"].Permission = "full"
	})
	s := Collect(opts)
	if len(s.Members) != 2 {
		t.Fatal(s)
	}
	if lead := s.Members[0]; lead.Repo != "" || lead.Permission != "full" || lead.Readonly || lead.ReviewOnly {
		t.Fatalf("roster overrode running member: %+v", lead)
	}
	if legacy := s.Members[1]; legacy.Repo != "web" {
		t.Fatalf("lost legacy fallback: %+v", legacy)
	}
}

func TestGeneratedWindowNameUsesWorkspaceOnlyOnScreen(t *testing.T) {
	opts, _ := boundBoard(t)
	const id = "window-12345678-1234-1234-1234-123456789abc"
	mutate(t, opts, func(reg *state.Registry) {
		task := reg.Tasks["stable"]
		delete(reg.Tasks, task.ID)
		task.ID, task.Name = id, id
		task.WorkDir = filepath.Join(task.Root, "auth-ui")
		reg.Tasks[id] = task
		for _, a := range reg.Agents {
			if a.TaskID == "stable" {
				a.TaskID = id
			}
		}
	})
	s := Collect(opts)
	frame := Render(s, RenderOptions{Width: 90, Height: 20})
	if s.TaskSlug != id || strings.Contains(frame, "window-") || strings.Count(frame, s.ProjectName) != 1 ||
		!strings.Contains(frame, s.ProjectName+" / auth-ui") {
		t.Fatalf("identity %q / %q leaked or repeated\n%s", s.TaskSlug, s.ProjectName, frame)
	}
}
