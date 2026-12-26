package team

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
)

// Scope identifies which layer a resolved team.md path belongs to.
type Scope string

const (
	ScopeExplicit Scope = "explicit"
	ScopeSession  Scope = "session"
	ScopeProject  Scope = "project"
)

// ResolveOptions configures hierarchical team.md path resolution.
type ResolveOptions struct {
	Paths        config.Paths
	ProjectKey   string
	TaskID       string
	TaskTeamFile string // session-level binding stored on task (custom --team path or TaskTeamFilePath)
	ExplicitFile string // explicit --file / --team / --team-file override (highest priority)
	Scope        string // optional forced scope: "project", "session" (alias "task")
}

// Resolved holds the selected team.md path, its scope, whether it currently exists,
// and the canonical project/session candidate paths for diagnostics and env export.
type Resolved struct {
	Path        string
	Scope       Scope
	Exists      bool
	ProjectPath string
	SessionPath string
}

// NormalizeScope validates and canonicalizes a CLI scope flag ("", "project", "session", "task").
func NormalizeScope(raw string) (Scope, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "project":
		return ScopeProject, nil
	case "session", "task":
		return ScopeSession, nil
	default:
		return "", fmt.Errorf("invalid scope %q (expected 'project' or 'session')", raw)
	}
}

// EnvScope returns "project" or "session" for REX_ADE_TEAM_SCOPE.
func (r Resolved) EnvScope() string {
	if r.Scope == ScopeProject {
		return string(ScopeProject)
	}
	if r.Scope == ScopeExplicit && r.ProjectPath != "" && filepath.Clean(r.Path) == filepath.Clean(r.ProjectPath) {
		return string(ScopeProject)
	}
	return string(ScopeSession)
}

// Resolve picks the effective team.md path according to layered priority:
//  1. ExplicitFile (--file / --team / --team-file)
//  2. Forced Scope ("project" or "session")
//  3. Existing session/task-level team.md (TaskTeamFile or TaskTeamFilePath)
//  4. Existing project-level team.md (ProjectTeamFilePath)
//  5. Default target when neither exists: project-level path (Exists=false)
func Resolve(opts ResolveOptions) (Resolved, error) {
	forced, err := NormalizeScope(opts.Scope)
	if err != nil {
		return Resolved{}, err
	}
	key, task := strings.TrimSpace(opts.ProjectKey), strings.TrimSpace(opts.TaskID)
	r := Resolved{SessionPath: strings.TrimSpace(opts.TaskTeamFile)}
	var standardSession string
	if opts.Paths.TeamsDir != "" && key != "" {
		if !validKey(key) {
			return Resolved{}, fmt.Errorf("invalid project key %q", key)
		}
		r.ProjectPath = opts.Paths.ProjectTeamFilePath(key)
		if task != "" {
			standardSession = opts.Paths.TaskTeamFilePath(key, task)
		}
		// Legacy records sometimes saved the project path as a task override.
		if r.SessionPath == "" || filepath.Clean(r.SessionPath) == filepath.Clean(r.ProjectPath) {
			r.SessionPath = standardSession
		}
	}

	if explicit := strings.TrimSpace(opts.ExplicitFile); explicit != "" {
		path, err := filepath.Abs(explicit)
		if err != nil {
			return Resolved{}, err
		}
		return r.selectFile(path, ScopeExplicit)
	}
	switch forced {
	case ScopeProject:
		if r.ProjectPath == "" {
			return Resolved{}, fmt.Errorf("cannot resolve project team.md: project context unavailable (pass --file <path>)")
		}
		return r.selectFile(r.ProjectPath, ScopeProject)
	case ScopeSession:
		if r.SessionPath == "" {
			return Resolved{}, fmt.Errorf("cannot resolve session team.md: run inside a rex-ade task tab or pass --file <path>")
		}
		return r.selectFile(r.SessionPath, ScopeSession)
	}
	if r.SessionPath != "" {
		selected, err := r.selectFile(r.SessionPath, ScopeSession)
		if err != nil || selected.Exists || r.ProjectPath == "" {
			return selected, err
		}
	}
	if standardSession != "" && standardSession != r.SessionPath {
		selected, err := r.selectFile(standardSession, ScopeSession)
		if err != nil || selected.Exists {
			return selected, err
		}
	}
	if r.ProjectPath != "" {
		return r.selectFile(r.ProjectPath, ScopeProject)
	}
	return Resolved{}, fmt.Errorf("no team.md context available, run inside a project directory or rex-ade task tab, or pass --file <path>")
}

func validKey(key string) bool {
	return key != "" && key != "." && key != ".." && filepath.Base(key) == key && !strings.ContainsAny(key, "/\\")
}

// An inaccessible override is different from a missing one. Falling through
// to the project file in that case could edit the wrong team.
func (r Resolved) selectFile(path string, scope Scope) (Resolved, error) {
	r.Path, r.Scope = path, scope
	if scope == ScopeSession {
		r.SessionPath = path
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil {
		return Resolved{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(path)
		if err != nil {
			return Resolved{}, err
		}
	}
	if !info.Mode().IsRegular() {
		return Resolved{}, fmt.Errorf("team path is not a regular file: %s", path)
	}
	r.Exists = true
	return r, nil
}
