package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/tui"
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
	if scheduler.CloseTask(window.ID) == nil || len(client.Blocks) != 1 {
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
	if err := sched.CloseTask("auth-feature"); err != nil {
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
		{ID: "t1", Name: "auth", Root: "/projA", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Alias: "@a", Lead: true, AgentSessionID: "s1"}}},
		{ID: "t2", Name: "ui", Root: "/projB", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Alias: "@b", Lead: true, Closed: true}}},
		{ID: "t3", Name: "active-one", Root: "/projA", Status: state.TaskStatusActive},
		{ID: "no-lead", Root: "/projA", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Alias: "@worker"}}},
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

func TestResumeCandidatesReflectRequestedPanesAndSessions(t *testing.T) {
	tasks := []*state.Task{{ID: "task", Root: "/demo", Status: state.TaskStatusClosed,
		Panes: []state.TaskPane{{Lead: true, Alias: "@lead", AgentSessionID: "lead"}, {Alias: "@dev", Closed: true, AgentSessionID: "dev"}}}}
	for _, tc := range []struct {
		restore tui.RestoreOptions
		want    string
	}{
		{tui.RestoreOptions{}, "1 1/1"},
		{tui.RestoreOptions{AllPanes: true}, "2 2/2"},
		{tui.RestoreOptions{AllPanes: true, Fresh: true}, "2 fresh"},
	} {
		var table bytes.Buffer
		writeTaskTable(&table, tasks, tc.restore)
		if got := strings.Join(strings.Fields(table.String()), " "); !strings.Contains(got, "task closed demo "+tc.want+" -") {
			t.Fatalf("%+v: %s", tc.restore, got)
		}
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

func TestResolveTeamFileAndMemberSetScopes(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))
	projectDir := filepath.Join(root, "myproj")
	if err := os.MkdirAll(filepath.Join(projectDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectDir, err := config.ResolveProjectRoot(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	projectTeamFile := paths.ProjectTeamFilePath(rec.Key)
	sessionTeamFile := paths.TaskTeamFilePath(rec.Key, "t1")

	client := rex.NewMockClient()
	ses, _ := client.CreateSession(rec.SessionLabel, projectDir)
	win, blk, _ := client.CreateWindow(ses.ID, "task:t1", projectDir, nil, nil)

	reg, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg.Tasks["t1"] = &state.Task{
		ID: "t1", Project: rec.Key, Root: projectDir, TeamFile: sessionTeamFile,
		SessionID: ses.ID, WindowID: win.ID, Status: state.TaskStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := reg.Save(); err != nil {
		reg.Close()
		t.Fatal(err)
	}
	reg.Close()

	t.Setenv("REX_ADE_TEAM_FILE", "")
	t.Setenv("REX_ADE_PROJECT_TEAM_FILE", "")
	t.Setenv("REX_ADE_TASK_TEAM_FILE", "")
	t.Setenv("REX_ADE_PROJECT", "")
	t.Setenv("REX_ADE_ROOT", "")
	t.Setenv("REX_ADE_TASK", "")
	t.Setenv("REX_BLOCK", "")

	// Outside a Rex tab: default resolves to project-level path; --scope session fails.
	key, resolved, err := resolveTeamFile(client, paths, projectDir, "", "")
	if err != nil || resolved.Path != projectTeamFile || resolved.Scope != team.ScopeProject || resolved.Exists || key != rec.Key {
		t.Fatalf("unexpected outside-tab project resolution: key=%q res=%+v err=%v", key, resolved, err)
	}
	if _, _, err := resolveTeamFile(client, paths, projectDir, "", "session"); err == nil {
		t.Fatal("expected --scope session outside task tab to fail")
	}

	// Inside a Rex tab with neither file existing: default targets project-level path.
	t.Setenv("REX_BLOCK", blk.ID)
	t.Setenv("REX_ADE_TEAM_FILE", projectTeamFile)
	t.Setenv("REX_ADE_PROJECT_TEAM_FILE", projectTeamFile)
	t.Setenv("REX_ADE_TASK_TEAM_FILE", sessionTeamFile)

	hReg, err := config.LoadHarnessRegistry("", func(bin string) (string, error) {
		if bin == "codex" || bin == "claude" {
			return "/usr/local/bin/" + bin, nil
		}
		return "", errors.New("not found")
	})
	if err != nil {
		t.Fatal(err)
	}

	// Default member set (neither exists, no --scope) writes to project-level team.md.
	resProj, issues, err := applyTeamMemberSet(client, paths, hReg, teamMemberSetOptions{
		WorkDir:  projectDir,
		LeadName: "lead",
		Name:     "coder",
		Harness:  "claude",
		Model:    "default",
		Role:     "Project Coder",
	})
	if err != nil || len(issues) != 0 {
		t.Fatalf("applyTeamMemberSet (default project) failed: issues=%v err=%v", issues, err)
	}
	if resProj.Path != projectTeamFile || resProj.Scope != team.ScopeProject {
		t.Fatalf("expected default member set to write project team %q, got %+v", projectTeamFile, resProj)
	}
	if _, err := os.Stat(projectTeamFile); err != nil {
		t.Fatalf("expected project team file to exist: %v", err)
	}
	if _, err := os.Stat(sessionTeamFile); !os.IsNotExist(err) {
		t.Fatalf("expected session team file NOT to exist yet, err=%v", err)
	}

	// --scope session bootstraps & writes to session-level team.md even though project exists.
	resSess, issues, err := applyTeamMemberSet(client, paths, hReg, teamMemberSetOptions{
		WorkDir:  projectDir,
		Scope:    "session",
		LeadName: "lead",
		Name:     "qa",
		Harness:  "codex",
		Model:    "default",
		Role:     "Session QA",
	})
	if err != nil || len(issues) != 0 {
		t.Fatalf("applyTeamMemberSet (--scope session) failed: issues=%v err=%v", issues, err)
	}
	if resSess.Path != sessionTeamFile || resSess.Scope != team.ScopeSession {
		t.Fatalf("expected --scope session to write session team %q, got %+v", sessionTeamFile, resSess)
	}

	// Once session-level exists, default resolution switches to session even though REX_ADE_TEAM_FILE is still projectTeamFile!
	key, resolved, err = resolveTeamFile(client, paths, projectDir, "", "")
	if err != nil || resolved.Path != sessionTeamFile || resolved.Scope != team.ScopeSession || !resolved.Exists || key != rec.Key+"--t1" {
		t.Fatalf("expected session team to take precedence dynamically, key=%q res=%+v err=%v", key, resolved, err)
	}

	// --scope project still targets project-level file.
	_, resolved, err = resolveTeamFile(client, paths, projectDir, "", "project")
	if err != nil || resolved.Path != projectTeamFile || resolved.Scope != team.ScopeProject || !resolved.Exists {
		t.Fatalf("expected --scope project to target project file, res=%+v err=%v", resolved, err)
	}

	// --file has highest priority over --scope and existing files.
	explicitFile := filepath.Join(root, "explicit.md")
	_, resolved, err = resolveTeamFile(client, paths, projectDir, explicitFile, "project")
	if err != nil || resolved.Path != explicitFile || resolved.Scope != team.ScopeExplicit {
		t.Fatalf("expected --file to take highest priority, res=%+v err=%v", resolved, err)
	}

	// Custom non-standard REX_ADE_TEAM_FILE override still works when no --scope/--file is passed.
	customEnvFile := filepath.Join(root, "override.md")
	t.Setenv("REX_ADE_TEAM_FILE", customEnvFile)
	_, resolved, err = resolveTeamFile(client, paths, projectDir, "", "")
	if err != nil || resolved.Path != customEnvFile {
		t.Fatalf("expected custom REX_ADE_TEAM_FILE %q, got %+v err=%v", customEnvFile, resolved, err)
	}

	// loadOrBootstrapTeam creates a minimal lead-only team with no default coder/reviewer.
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

func TestLastClosedIgnoresLaterRename(t *testing.T) {
	tasks := []*state.Task{
		{ID: "renamed", Status: state.TaskStatusClosed, ClosedAt: time.Unix(1, 0), UpdatedAt: time.Unix(4, 0), Panes: []state.TaskPane{{Lead: true}}},
		{ID: "empty", Status: state.TaskStatusClosed, ClosedAt: time.Unix(3, 0)},
		{ID: "last", Status: state.TaskStatusClosed, ClosedAt: time.Unix(2, 0), Panes: []state.TaskPane{{Lead: true}}},
	}
	if got := filterResumableTasks(tasks, "", true); len(got) != 2 || got[0].ID != "last" {
		t.Fatalf("wrong resume order: %+v", got)
	}
}
