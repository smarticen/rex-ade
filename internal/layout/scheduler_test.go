package layout

import (
	"errors"
	"github.com/smarticen/rex-ade/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/team"
)

func testLookPath(bins ...string) config.LookPathFunc {
	m := map[string]bool{}
	for _, b := range bins {
		m[b] = true
	}
	return func(file string) (string, error) {
		if m[file] {
			return "/usr/local/bin/" + file, nil
		}
		return "", errors.New("not found")
	}
}

func TestColdStartMultiRepoAndSlotRecycling(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	reg, err := config.LoadHarnessRegistry("", testLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	mc := rex.NewMockClient()
	sched := &Scheduler{Client: mc, Paths: paths, Registry: reg}

	// Create a multi-repo workspace (backend + frontend) with NO team.md yet
	wsDir := filepath.Join(tmp, "commerce-platform")
	for _, sub := range []string{"backend/.git", "frontend/.git"} {
		if err := os.MkdirAll(filepath.Join(wsDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	openRes, err := sched.OpenProject(wsDir)
	if err != nil {
		t.Fatalf("OpenProject failed: %v", err)
	}
	if !openRes.Created {
		t.Fatalf("expected new session, got %+v", openRes)
	}
	if len(openRes.Project.Repos) != 2 || openRes.Project.Repos[0] != "backend" || openRes.Project.Repos[1] != "frontend" {
		t.Fatalf("expected discovered repos [backend frontend], got %v", openRes.Project.Repos)
	}

	// Cold-start CreateTask succeeds WITHOUT a pre-existing team.md
	taskRes, err := sched.CreateTask(openRes.Project, openRes.Session.ID, "checkout-v2", false)
	if err != nil {
		t.Fatalf("cold-start CreateTask failed: %v", err)
	}
	if !taskRes.ColdStart {
		t.Fatalf("expected ColdStart=true")
	}
	joinedCmd := strings.Join(taskRes.LeadCommand, " ")
	if !strings.Contains(joinedCmd, "not created yet") || !strings.Contains(joinedCmd, "repos=[backend,frontend]") {
		t.Fatalf("expected cold-start multi-repo context in lead cmd, got: %s", joinedCmd)
	}

	// Simulate lead agent authoring per-task team.md on demand
	tm := &team.Team{
		Version: 1,
		Layout: team.LayoutConfig{
			Mode:       "sidebar",
			MaxPanes:   3,
			BoardRatio: 16,
		},
		Lead: "lead",
		Members: map[string]team.Member{
			"lead": {
				Name:       "lead",
				Harness:    "codex",
				Model:      "default",
				Reasoning:  "high",
				Permission: "full",
				Lifecycle:  "teammate",
				Role:       "Coordinator",
			},
			"coder": {
				Name:       "coder",
				Harness:    "claude",
				Model:      "default",
				Reasoning:  "medium",
				Permission: "full",
				Lifecycle:  "ephemeral",
				Repo:       "backend",
				Role:       "Backend dev",
			},
			"reviewer": {
				Name:       "reviewer",
				Harness:    "codex",
				Model:      "default",
				Reasoning:  "high",
				Permission: "full",
				Lifecycle:  "ephemeral",
				Readonly:   true,
				Role:       "Reviewer",
			},
		},
		Body: "# Task Collaboration\n",
	}
	if err := team.SaveWithSnapshot(paths, openRes.Project.Key+"--checkout-v2", taskRes.TeamFile, tm); err != nil {
		t.Fatal(err)
	}

	// Fill all 3 sidebar worker slots
	var spawned []rex.Block
	for i := 0; i < 3; i++ {
		res, err := sched.SpawnMember(openRes.Project, SpawnOptions{
			SessionID: openRes.Session.ID,
			WindowID:  taskRes.Window.ID,
			Member:    "coder", Lifecycle: "ephemeral",
			TaskSlug: "checkout-v2",
		})
		if err != nil {
			t.Fatalf("spawn #%d failed: %v", i+1, err)
		}
		spawned = append(spawned, res.Block)
	}

	// 4th spawn should fail while all 3 workers are still working
	if _, err := sched.SpawnMember(openRes.Project, SpawnOptions{
		SessionID: openRes.Session.ID,
		WindowID:  taskRes.Window.ID,
		Member:    "reviewer",
		TaskSlug:  "checkout-v2",
	}); err == nil {
		t.Fatalf("expected slot pool full error when all 3 workers are working")
	}

	// Mark first worker done -> 4th spawn recycles that slot cleanly
	b := mc.Blocks[spawned[0].ID]
	b.ProgramStatus = rex.StatusDone
	mc.Blocks[spawned[0].ID] = b
	opts := SpawnOptions{SessionID: openRes.Session.ID, WindowID: taskRes.Window.ID, Member: "reviewer"}
	if _, err := sched.SpawnMember(openRes.Project, opts); err == nil {
		t.Fatal("done without result was recycled")
	}
	registry, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	agent := registry.Agents[b.ID]
	if err := agent.Transition("completed", "tests passed"); err != nil {
		t.Fatal(err)
	}
	agent.Lifecycle = "teammate"
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	registry.Close()
	if _, err := sched.SpawnMember(openRes.Project, opts); err == nil {
		t.Fatal("teammate recycled")
	}
	registry, err = state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	registry.Agents[b.ID].Lifecycle = "ephemeral"
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	registry.Close()

	res, err := sched.SpawnMember(openRes.Project, SpawnOptions{
		SessionID: openRes.Session.ID,
		WindowID:  taskRes.Window.ID,
		Member:    "reviewer",
		TaskSlug:  "checkout-v2",
	})
	if err != nil || !res.Recycled {
		t.Fatalf("expected slot recycle to succeed, got res=%+v err=%v", res, err)
	}
}

func TestProjectIdentityAndIsolation(testingContext *testing.T) {
	root := testingContext.TempDir()
	client := rex.NewMockClient()
	paths := config.NewPaths(filepath.Join(root, "config"), filepath.Join(root, "state"))
	scheduler := Scheduler{Paths: paths, Client: client}
	var previous string
	for _, parent := range []string{"one", "two"} {
		dir := filepath.Join(root, parent, "backend")
		if err := os.MkdirAll(dir, 0700); err != nil {
			testingContext.Fatal(err)
		}
		opened, err := scheduler.OpenProject(dir)
		if err != nil || opened.Session.ID == previous {
			testingContext.Fatal(opened, err)
		}
		previous = opened.Session.ID
		again, err := scheduler.OpenProject(dir)
		if err != nil || again.Session.ID != previous {
			testingContext.Fatal(again, err)
		}
		if _, err := ensureGitWorktree(dir, "task"); err == nil {
			testingContext.Fatal("isolation failed open")
		}
	}
}

func TestCreateTaskReusesProjectTeam(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	reg, err := config.LoadHarnessRegistry("", testLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	mc := rex.NewMockClient()
	sched := &Scheduler{Client: mc, Paths: paths, Registry: reg}

	wsDir := filepath.Join(tmp, "proj-reuse")
	if err := os.MkdirAll(filepath.Join(wsDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	openRes, err := sched.OpenProject(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	projectTeamFile := paths.ProjectTeamFilePath(openRes.Project.Key)
	tm := &team.Team{
		Version: 1,
		Layout:  team.LayoutConfig{Mode: "sidebar", MaxPanes: 3, BoardRatio: 16},
		Lead:    "architect",
		Members: map[string]team.Member{
			"architect": {Name: "architect", Harness: "codex", Model: "default", Reasoning: "high", Permission: "full", Lifecycle: "teammate", Role: "Architect"},
			"coder":     {Name: "coder", Harness: "claude", Model: "default", Reasoning: "medium", Permission: "full", Lifecycle: "teammate", Role: "Coder"},
		},
	}
	if err := team.SaveWithSnapshot(paths, openRes.Project.Key, projectTeamFile, tm); err != nil {
		t.Fatal(err)
	}

	taskRes, err := sched.CreateTask(openRes.Project, openRes.Session.ID, "payments", false)
	if err != nil {
		t.Fatalf("CreateTask with project team failed: %v", err)
	}
	if taskRes.ColdStart || taskRes.TeamScope != team.ScopeProject || taskRes.TeamFile != projectTeamFile || taskRes.LeadBlock.Label != "@architect" {
		t.Fatalf("unexpected CreateTask result with project team: %+v", taskRes)
	}
	if taskRes.TaskTeamFile == "" || taskRes.TaskTeamFile == projectTeamFile {
		t.Fatalf("expected distinct session override path, got %q", taskRes.TaskTeamFile)
	}

	store, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	stored := store.Tasks["payments"]
	store.Close()
	if stored == nil || stored.TeamFile != taskRes.TaskTeamFile {
		t.Fatalf("expected Task.TeamFile to preserve session path %q, got %+v", taskRes.TaskTeamFile, stored)
	}
}
