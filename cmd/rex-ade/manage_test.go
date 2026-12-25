package main

import (
	"errors"
	"flag"
	"path/filepath"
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

func TestFilterResumableTasks(t *testing.T) {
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

func TestResolveTaskTeamFileAndBootstrap(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(root+"/cfg", root+"/state")
	client := rex.NewMockClient()
	ses, _ := client.CreateSession("proj", root)
	win, blk, _ := client.CreateWindow(ses.ID, "task:t1", root, nil, nil)

	taskTeamFile := paths.TaskTeamFilePath("proj-abc123", "t1")
	reg, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg.Tasks["t1"] = &state.Task{
		ID: "t1", Project: "proj-abc123", Root: root, TeamFile: taskTeamFile,
		SessionID: ses.ID, WindowID: win.ID, Status: state.TaskStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := reg.Save(); err != nil {
		reg.Close()
		t.Fatal(err)
	}
	reg.Close()

	// Without env or block, returns error instead of fabricating a project-wide path.
	t.Setenv("REX_ADE_TEAM_FILE", "")
	t.Setenv("REX_BLOCK", "")
	if _, _, err := resolveTaskTeamFile(client, paths, ""); err == nil {
		t.Fatal("expected error when no task team context is present")
	}

	// Falls back to active tab's Task.TeamFile via REX_BLOCK.
	t.Setenv("REX_BLOCK", blk.ID)
	key, file, err := resolveTaskTeamFile(client, paths, "")
	if err != nil || file != taskTeamFile || key != "proj-abc123--t1" {
		t.Fatalf("unexpected task team resolution: key=%q file=%q err=%v", key, file, err)
	}

	// REX_ADE_TEAM_FILE takes precedence over block lookup.
	envFile := filepath.Join(root, "override.md")
	t.Setenv("REX_ADE_TEAM_FILE", envFile)
	_, file, err = resolveTaskTeamFile(client, paths, "")
	if err != nil || file != envFile {
		t.Fatalf("expected REX_ADE_TEAM_FILE override %q, got %q err=%v", envFile, file, err)
	}

	// loadOrBootstrapTeam creates a minimal lead-only team with no default coder/reviewer.
	hReg, err := config.LoadHarnessRegistry("", func(bin string) (string, error) {
		if bin == "codex" {
			return "/usr/local/bin/codex", nil
		}
		return "", errors.New("not found")
	})
	if err != nil {
		t.Fatal(err)
	}
	tm, err := loadOrBootstrapTeam(filepath.Join(root, "missing.md"), "lead", hReg)
	if err != nil {
		t.Fatal(err)
	}
	if tm.Lead != "lead" || len(tm.Members) != 1 || tm.Members["lead"].Harness != "codex" || tm.Members["lead"].Model != "default" {
		t.Fatalf("unexpected bootstrapped lead-only team: %+v", tm)
	}
}

func TestFilterTaskListDefaultsAndFlags(t *testing.T) {
	tasks := []*state.Task{
		{ID: "a-active", Root: "/projA", Status: state.TaskStatusActive},
		{ID: "a-closed", Root: "/projA", Status: state.TaskStatusClosed},
		{ID: "b-closed", Root: "/projB", Status: state.TaskStatusClosed},
		{ID: "b-arch", Root: "/projB", Status: state.TaskStatusArchived},
	}

	gotDefault := filterTaskList(tasks, "/projA", false, false, "")
	if len(gotDefault) != 3 {
		t.Fatalf("default filterTaskList expected 3 non-archived across projects, got %+v", gotDefault)
	}

	gotHere := filterTaskList(tasks, "/projA", true, false, "")
	if len(gotHere) != 2 || gotHere[0].ID != "a-active" || gotHere[1].ID != "a-closed" {
		t.Fatalf("--here filterTaskList expected 2 tasks in /projA, got %+v", gotHere)
	}

	gotAll := filterTaskList(tasks, "/projA", false, true, "")
	if len(gotAll) != 4 {
		t.Fatalf("--all filterTaskList expected 4 tasks including archived, got %+v", gotAll)
	}

	gotArchivedOnly := filterTaskList(tasks, "/projA", false, false, "archived")
	if len(gotArchivedOnly) != 1 || gotArchivedOnly[0].ID != "b-arch" {
		t.Fatalf("--status archived expected b-arch, got %+v", gotArchivedOnly)
	}
}

