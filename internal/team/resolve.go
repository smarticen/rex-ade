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
	forcedScope, err := NormalizeScope(opts.Scope)
	if err != nil {
		return Resolved{}, err
	}

	projectPath := ""
	if opts.Paths.TeamsDir != "" && strings.TrimSpace(opts.ProjectKey) != "" {
		projectPath = opts.Paths.ProjectTeamFilePath(strings.TrimSpace(opts.ProjectKey))
	}

	defaultSessionPath := ""
	if opts.Paths.TeamsDir != "" && strings.TrimSpace(opts.ProjectKey) != "" && strings.TrimSpace(opts.TaskID) != "" {
		defaultSessionPath = opts.Paths.TaskTeamFilePath(strings.TrimSpace(opts.ProjectKey), strings.TrimSpace(opts.TaskID))
	}

	taskTeamFile := strings.TrimSpace(opts.TaskTeamFile)
	// Never treat the project-level path as a session override if a legacy record ever stored it.
	if taskTeamFile != "" && projectPath != "" && filepath.Clean(taskTeamFile) == filepath.Clean(projectPath) {
		taskTeamFile = ""
	}

	sessionPath := taskTeamFile
	if sessionPath == "" {
		sessionPath = defaultSessionPath
	}

	if explicit := strings.TrimSpace(opts.ExplicitFile); explicit != "" {
		abs, absErr := filepath.Abs(explicit)
		if absErr != nil {
			return Resolved{}, absErr
		}
		return Resolved{
			Path:        abs,
			Scope:       ScopeExplicit,
			Exists:      fileExists(abs),
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil
	}

	switch forcedScope {
	case ScopeProject:
		if projectPath == "" {
			return Resolved{}, fmt.Errorf("cannot resolve project team.md: project context unavailable (pass --file <path>)")
		}
		return Resolved{
			Path:        projectPath,
			Scope:       ScopeProject,
			Exists:      fileExists(projectPath),
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil

	case ScopeSession:
		if sessionPath == "" {
			return Resolved{}, fmt.Errorf("cannot resolve session team.md: run inside a rex-ade task tab or pass --file <path>")
		}
		return Resolved{
			Path:        sessionPath,
			Scope:       ScopeSession,
			Exists:      fileExists(sessionPath),
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil
	}

	// Automatic resolution: existing session > existing project > project default.
	if sessionPath != "" && fileExists(sessionPath) {
		return Resolved{
			Path:        sessionPath,
			Scope:       ScopeSession,
			Exists:      true,
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil
	}
	if defaultSessionPath != "" && defaultSessionPath != sessionPath && fileExists(defaultSessionPath) {
		return Resolved{
			Path:        defaultSessionPath,
			Scope:       ScopeSession,
			Exists:      true,
			ProjectPath: projectPath,
			SessionPath: defaultSessionPath,
		}, nil
	}
	if projectPath != "" && fileExists(projectPath) {
		return Resolved{
			Path:        projectPath,
			Scope:       ScopeProject,
			Exists:      true,
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil
	}
	if projectPath != "" {
		return Resolved{
			Path:        projectPath,
			Scope:       ScopeProject,
			Exists:      false,
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil
	}
	if sessionPath != "" {
		return Resolved{
			Path:        sessionPath,
			Scope:       ScopeSession,
			Exists:      false,
			ProjectPath: projectPath,
			SessionPath: sessionPath,
		}, nil
	}
	return Resolved{}, fmt.Errorf("no team.md context available; run inside a project directory or rex-ade task tab, or pass --file <path>")
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
