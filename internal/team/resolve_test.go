package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
)

func TestResolvePriority(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	projKey := "demo-123456"
	taskID := "task-1"
	projectPath := paths.ProjectTeamFilePath(projKey)
	sessionPath := paths.TaskTeamFilePath(projKey, taskID)

	// 1. Neither exists -> defaults to project-level path with Exists=false.
	res, err := Resolve(ResolveOptions{
		Paths:      paths,
		ProjectKey: projKey,
		TaskID:     taskID,
	})
	if err != nil {
		t.Fatalf("Resolve (neither exists) failed: %v", err)
	}
	if res.Path != projectPath || res.Scope != ScopeProject || res.Exists || res.ProjectPath != projectPath || res.SessionPath != sessionPath || res.EnvScope() != "project" {
		t.Fatalf("unexpected resolution when neither exists: %+v", res)
	}

	// 2. Forced --scope session (and alias 'task') when neither exists -> session path.
	for _, scope := range []string{"session", "task"} {
		res, err = Resolve(ResolveOptions{
			Paths:      paths,
			ProjectKey: projKey,
			TaskID:     taskID,
			Scope:      scope,
		})
		if err != nil {
			t.Fatalf("Resolve (scope=%s) failed: %v", scope, err)
		}
		if res.Path != sessionPath || res.Scope != ScopeSession || res.Exists || res.EnvScope() != "session" {
			t.Fatalf("unexpected resolution for scope=%s: %+v", scope, res)
		}
	}

	// 3. Only project exists -> resolves to project.
	if err := os.WriteFile(projectPath, []byte("project"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(ResolveOptions{
		Paths:      paths,
		ProjectKey: projKey,
		TaskID:     taskID,
	})
	if err != nil {
		t.Fatalf("Resolve (project only) failed: %v", err)
	}
	if res.Path != projectPath || res.Scope != ScopeProject || !res.Exists {
		t.Fatalf("expected project path, got %+v", res)
	}

	// 4. Both exist -> session wins over project.
	if err := os.WriteFile(sessionPath, []byte("session"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(ResolveOptions{
		Paths:      paths,
		ProjectKey: projKey,
		TaskID:     taskID,
	})
	if err != nil {
		t.Fatalf("Resolve (both exist) failed: %v", err)
	}
	if res.Path != sessionPath || res.Scope != ScopeSession || !res.Exists {
		t.Fatalf("expected session path to win, got %+v", res)
	}

	// 5. Forced --scope project wins even when session exists.
	res, err = Resolve(ResolveOptions{
		Paths:      paths,
		ProjectKey: projKey,
		TaskID:     taskID,
		Scope:      "project",
	})
	if err != nil {
		t.Fatalf("Resolve (forced project) failed: %v", err)
	}
	if res.Path != projectPath || res.Scope != ScopeProject || !res.Exists {
		t.Fatalf("expected forced project path, got %+v", res)
	}

	// 6. Explicit file wins over both files and forced scope.
	explicitPath := filepath.Join(tmp, "custom-team.md")
	if err := os.WriteFile(explicitPath, []byte("explicit"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(ResolveOptions{
		Paths:        paths,
		ProjectKey:   projKey,
		TaskID:       taskID,
		Scope:        "project",
		ExplicitFile: explicitPath,
	})
	if err != nil {
		t.Fatalf("Resolve (explicit) failed: %v", err)
	}
	if res.Path != explicitPath || res.Scope != ScopeExplicit || !res.Exists {
		t.Fatalf("expected explicit path, got %+v", res)
	}

	// 7. Custom TaskTeamFile (e.g. from --team) resolves as session when it exists.
	customTaskFile := filepath.Join(tmp, "bound-team.md")
	if err := os.WriteFile(customTaskFile, []byte("bound"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(ResolveOptions{
		Paths:        paths,
		ProjectKey:   projKey,
		TaskID:       "task-other",
		TaskTeamFile: customTaskFile,
	})
	if err != nil {
		t.Fatalf("Resolve (custom task team) failed: %v", err)
	}
	if res.Path != customTaskFile || res.Scope != ScopeSession || !res.Exists {
		t.Fatalf("expected custom task team as session scope, got %+v", res)
	}

	// 8. Forced --scope session without task context returns error.
	if _, err := Resolve(ResolveOptions{
		Paths:      paths,
		ProjectKey: projKey,
		Scope:      "session",
	}); err == nil {
		t.Fatal("expected error for --scope session without task context")
	}

	// 9. Invalid scope returns error.
	if _, err := Resolve(ResolveOptions{
		Paths:      paths,
		ProjectKey: projKey,
		Scope:      "global",
	}); err == nil || !strings.Contains(err.Error(), "invalid scope") {
		t.Fatalf("expected invalid scope error, got %v", err)
	}
}

func TestBrokenSessionCannotRedirectAnEditToTheProject(t *testing.T) {
	paths, key, project := historyFixture(t)
	if err := os.WriteFile(project, []byte(handwrittenTeam), 0600); err != nil {
		t.Fatal(err)
	}
	session := paths.TaskTeamFilePath(key, "task")
	if err := os.Mkdir(session, 0700); err != nil {
		t.Fatal(err)
	}
	opts := ResolveOptions{Paths: paths, ProjectKey: key, TaskID: "task", TaskTeamFile: project}
	if got, err := Resolve(opts); err == nil {
		t.Fatalf("invalid override silently selected %+v", got)
	}
	opts.Scope = "project"
	if got, err := Resolve(opts); err != nil || got.Path != project || !got.Exists {
		t.Fatalf("explicit project scope failed: %+v, %v", got, err)
	}
	opts.Scope = ""
	opts.ProjectKey = "../outside"
	if _, err := Resolve(opts); err == nil {
		t.Fatal("project key escaped the team directory")
	}
}

func TestMissingBindingFallsBackToExistingSession(t *testing.T) {
	p, key, _ := historyFixture(t)
	session := p.TaskTeamFilePath(key, "task")
	if err := os.WriteFile(session, []byte(handwrittenTeam), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(ResolveOptions{Paths: p, ProjectKey: key, TaskID: "task", TaskTeamFile: filepath.Join(t.TempDir(), "deleted.md")})
	if err != nil || got.Path != session || got.SessionPath != session || got.Scope != ScopeSession {
		t.Fatalf("resolution %+v, %v", got, err)
	}
}
