package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestInterleavedOptions(testingContext *testing.T) {
	flags := flag.NewFlagSet("send", flag.ContinueOnError)
	expect := flags.Bool("expect-reply", false, "")
	reason := flags.String("reasoning", "", "")
	worktree := flags.Bool("worktree", false, "")
	parseFlags(flags, []string{"@dev", "hello", "--expect-reply", "--reasoning", "xhigh", "--worktree", "--", "--literal"})
	if !*expect || !*worktree || *reason != "xhigh" || flags.NArg() != 3 || flags.Arg(2) != "--literal" {
		testingContext.Fatal(flags.Args())
	}
}
func TestRejectUnmanagedWindow(testingContext *testing.T) {
	root := testingContext.TempDir()
	client := rex.NewMockClient()
	session, _ := client.CreateSession("user", root)
	window, _, _ := client.CreateWindow(session.ID, "task:user", root, nil, nil)
	scheduler := layout.Scheduler{Client: client, Paths: config.NewPaths(root, root)}
	if closeTask(&scheduler, window.ID) == nil || len(client.Blocks) != 1 {
		testingContext.Fatal("ordinary window closed")
	}
}

func TestCloseTaskByNameUpdatesTaskStatus(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(root+"/cfg", root+"/state")
	client := rex.NewMockClient()
	ses, _ := client.CreateSession("proj", root)
	win, blk, _ := client.CreateWindow(ses.ID, "task:auth", root, nil, nil)

	reg, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg.Agents[blk.ID] = &state.Agent{
		Project: "p1", Root: root, Task: "auth", TaskID: "auth",
		Session: ses.ID, Window: win.ID, Block: blk.ID, Alias: "@lead",
		Lead: true, Lifecycle: "teammate", Harness: "codex", Phase: "ready", Updated: now,
	}
	reg.Tasks["auth"] = &state.Task{
		ID: "auth", Name: "auth-feature", Project: "p1", Root: root,
		SessionID: ses.ID, WindowID: win.ID, Status: state.TaskStatusActive,
		Panes:     []state.TaskPane{{Order: 0, Alias: "@lead", Lead: true, BlockID: blk.ID, Harness: "codex"}},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := reg.Save(); err != nil {
		reg.Close()
		t.Fatal(err)
	}
	reg.Close()

	sched := &layout.Scheduler{Client: client, Paths: paths}
	if err := closeTask(sched, "auth-feature"); err != nil {
		t.Fatalf("closeTask by name failed: %v", err)
	}
	if _, exists := client.Windows[win.ID]; exists {
		t.Fatal("expected window to be closed")
	}
	reg, err = state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if reg.Tasks["auth"].Status != state.TaskStatusClosed || reg.Tasks["auth"].ActivePaneCount() != 1 {
		t.Fatalf("expected closed task preserving pane, got %+v", reg.Tasks["auth"])
	}
}

func TestPromptPickTaskAndFilter(t *testing.T) {
	tasks := []*state.Task{
		{ID: "t1", Name: "auth", Root: "/projA", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Alias: "@a", AgentSessionID: "s1"}}},
		{ID: "t2", Name: "ui", Root: "/projB", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Alias: "@b"}}},
		{ID: "t3", Name: "active-one", Root: "/projA", Status: state.TaskStatusActive},
	}
	onlyA := filterResumableTasks(tasks, "/projA", false)
	if len(onlyA) != 1 || onlyA[0].ID != "t1" {
		t.Fatalf("filterResumableTasks(/projA) = %+v", onlyA)
	}
	all := filterResumableTasks(tasks, "/projA", true)
	if len(all) != 2 {
		t.Fatalf("filterResumableTasks(all) = %+v", all)
	}

	var out bytes.Buffer
	picked, err := promptPickTask(strings.NewReader("2\n"), &out, all)
	if err != nil || picked.ID != "t2" {
		t.Fatalf("promptPickTask(2) = %+v err=%v", picked, err)
	}
	pickedDefault, err := promptPickTask(strings.NewReader("\n"), &out, all)
	if err != nil || pickedDefault.ID != "t1" {
		t.Fatalf("promptPickTask(empty) = %+v err=%v", pickedDefault, err)
	}
}

func TestCaptureEnvSession(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(root+"/cfg", root+"/state")
	reg, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg.Agents["blk-codex"] = &state.Agent{
		Block: "blk-codex", Session: "ses-1", Window: "win-1", Alias: "@architect",
		Project: "p1", Root: root, Task: "t1", TaskID: "t1", Lead: true, Harness: "codex",
		Phase: "ready", Updated: now,
	}
	reg.Tasks["t1"] = &state.Task{
		ID: "t1", Project: "p1", Root: root, SessionID: "ses-1", WindowID: "win-1",
		Status: state.TaskStatusActive, CreatedAt: now, UpdatedAt: now,
		Panes: []state.TaskPane{{Order: 0, Alias: "@architect", Lead: true, Harness: "codex", BlockID: "blk-codex"}},
	}
	if err := reg.Save(); err != nil {
		reg.Close()
		t.Fatal(err)
	}
	reg.Close()

	t.Setenv("REX_BLOCK", "blk-codex")
	t.Setenv("CODEX_THREAD_ID", "01a2a7a5-env1-77a3-8dc7-000000000099")
	captureEnvSession(paths)

	reg, err = state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if got := reg.Agents["blk-codex"].AgentSessionID; got != "01a2a7a5-env1-77a3-8dc7-000000000099" {
		t.Fatalf("AgentSessionID = %q, want CODEX_THREAD_ID", got)
	}
	if got := reg.Tasks["t1"].Panes[0].AgentSessionID; got != "01a2a7a5-env1-77a3-8dc7-000000000099" {
		t.Fatalf("TaskPane.AgentSessionID = %q, want CODEX_THREAD_ID", got)
	}
}

