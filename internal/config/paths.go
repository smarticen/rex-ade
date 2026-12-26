package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/smarticen/rex-ade/internal/state"
)

// Paths holds all local directories used by rex-ade.
// All team.md files live outside project Git repositories to avoid polluting source trees.
type Paths struct {
	ConfigDir    string
	StateDir     string
	TeamsDir     string
	SnapshotsDir string
	ContextDir   string
	SessionsDir  string
	InboxDir     string
	DeliveredDir string
	HarnessesCfg string
	SkillFile    string
	ProjectsFile string
}

// DefaultPaths resolves XDG-compliant local paths for rex-ade.
func DefaultPaths() (Paths, error) {
	cfgRoot, err := defaultRoot("REX_ADE_CONFIG_DIR", "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return Paths{}, err
	}
	stateRoot, err := defaultRoot("REX_ADE_STATE_DIR", "XDG_STATE_HOME", filepath.Join(".local", "state"))
	if err != nil {
		return Paths{}, err
	}
	return NewPaths(cfgRoot, stateRoot), nil
}

// A spawned Rex pane may change directory. Resolve relative overrides once,
// in the launcher, and look up the user's home only when a default needs it.
func defaultRoot(override, xdg, fallback string) (string, error) {
	if root := os.Getenv(override); root != "" {
		return filepath.Abs(root)
	}
	root := os.Getenv(xdg)
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, fallback)
	}
	return filepath.Abs(filepath.Join(root, "rex-ade"))
}

// NewPaths constructs Paths from explicit config and state roots (useful in tests).
func NewPaths(cfgRoot, stateRoot string) Paths {
	teamsDir := filepath.Join(cfgRoot, "teams")
	return Paths{
		ConfigDir:    cfgRoot,
		StateDir:     stateRoot,
		TeamsDir:     teamsDir,
		SnapshotsDir: filepath.Join(teamsDir, ".snapshots"),
		ContextDir:   filepath.Join(stateRoot, "ctx"),
		SessionsDir:  filepath.Join(stateRoot, "sessions"),
		InboxDir:     filepath.Join(stateRoot, "inbox"),
		DeliveredDir: filepath.Join(stateRoot, "delivered"),
		HarnessesCfg: filepath.Join(cfgRoot, "harnesses.toml"),
		SkillFile:    filepath.Join(cfgRoot, "SKILL.md"),
		ProjectsFile: filepath.Join(cfgRoot, "projects.json"),
	}
}

// EnsureDirs creates all required local directories.
func (p Paths) EnsureDirs() error {
	dirs := []string{
		p.ConfigDir,
		p.TeamsDir,
		p.SnapshotsDir,
		p.ContextDir,
		p.SessionsDir,
		p.InboxDir,
		p.DeliveredDir,
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9-]+`)

// SanitizeSlug converts an arbitrary name into a safe lowercase slug.
func SanitizeSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "workspace"
	}
	return s
}

// DiscoverRepos detects Git repositories under workspaceRoot.
// If workspaceRoot itself is a Git repo, returns ["."].
// Otherwise scans immediate child directories to support multi-repo workspaces (like Codex multi-root projects).
func DiscoverRepos(workspaceRoot string) []string {
	if _, err := os.Stat(filepath.Join(workspaceRoot, ".git")); err == nil {
		return []string{"."}
	}
	entries, err := os.ReadDir(workspaceRoot)
	if err != nil {
		return nil
	}
	var repos []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, err := os.Stat(filepath.Join(workspaceRoot, e.Name(), ".git")); err == nil {
			repos = append(repos, e.Name())
		}
	}
	sort.Strings(repos)
	return repos
}

// ResolveProjectRoot resolves the workspace root for dir.
// Supports both single-repo projects and multi-repo parent directories:
// if dir itself contains child Git repos, it is kept as the multi-repo workspace root;
// otherwise walks upward to find a single .git root, falling back to dir.
func ResolveProjectRoot(dir string) (string, error) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	// If dir itself is a multi-repo container (has child .git dirs), preserve it as workspace root.
	if repos := DiscoverRepos(abs); len(repos) > 0 && repos[0] != "." {
		return abs, nil
	}
	cur := abs
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		cur = parent
	}
}

// ProjectKey generates a deterministic, human-readable key "<slug>-<6hex>" for a project root.
func ProjectKey(projectRoot string) string {
	base := SanitizeSlug(filepath.Base(projectRoot))
	sum := sha256.Sum256([]byte(projectRoot))
	return base + "-" + hex.EncodeToString(sum[:])[:6]
}

// ProjectTeamFilePath returns the shared project-level team.md path.
func (p Paths) ProjectTeamFilePath(projectKey string) string {
	return filepath.Join(p.TeamsDir, projectKey+".md")
}

// TaskTeamFilePath returns the isolated session/task-level team.md path for a single task tab.
func (p Paths) TaskTeamFilePath(projectKey, taskID string) string {
	return filepath.Join(p.TeamsDir, projectKey+"--"+SanitizeSlug(taskID)+".md")
}

// SessionLabel returns the Rex session label for a project root.
func SessionLabel(projectRoot string) string {
	return "proj:" + ProjectKey(projectRoot)
}

// ProjectRecord stores the mapping between project key, absolute path, and discovered repos.
type ProjectRecord struct {
	Key          string   `json:"key"`
	Root         string   `json:"root"`
	Repos        []string `json:"repos,omitempty"`
	SessionLabel string   `json:"session_label"`
}

// RegisterProject persists the project-key <-> root (+ multi-repo list) mapping in projects.json.
func (p Paths) RegisterProject(projectRoot string) (ProjectRecord, error) {
	if strings.TrimSpace(projectRoot) == "" || !utf8.ValidString(projectRoot) || strings.IndexByte(projectRoot, 0) >= 0 {
		return ProjectRecord{}, fmt.Errorf("invalid project root")
	}
	projectRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return ProjectRecord{}, err
	}
	if err := p.EnsureDirs(); err != nil {
		return ProjectRecord{}, err
	}
	unlock, err := state.LockOperation(p.ConfigDir, "projects")
	if err != nil {
		return ProjectRecord{}, err
	}
	defer unlock()
	records, err := p.readProjects()
	if err != nil {
		return ProjectRecord{}, err
	}
	rec := ProjectRecord{
		Key:          ProjectKey(projectRoot),
		Root:         projectRoot,
		Repos:        DiscoverRepos(projectRoot),
		SessionLabel: SessionLabel(projectRoot),
	}
	if previous, ok := records[rec.Key]; ok {
		if previous.Root != rec.Root {
			return ProjectRecord{}, fmt.Errorf("project key collision")
		}
		if previous.SessionLabel == rec.SessionLabel && slices.Equal(previous.Repos, rec.Repos) {
			return rec, nil
		}
	}
	records[rec.Key] = rec
	if err := state.Write(p.ProjectsFile, records); err != nil {
		return ProjectRecord{}, err
	}
	return rec, nil
}

// readProjects loads a detached index. Missing projects are still valid
// records so users can forget them after moving or deleting a repository.
func (p Paths) readProjects() (map[string]ProjectRecord, error) {
	records := map[string]ProjectRecord{}
	data, err := os.ReadFile(p.ProjectsFile)
	if err != nil {
		if os.IsNotExist(err) {
			return records, nil
		}
		return nil, err
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("invalid projects file: invalid UTF-8")
	}
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("invalid projects file: %w", err)
	}
	if records == nil {
		return nil, fmt.Errorf("invalid projects file")
	}
	for key, rec := range records {
		if key == "" || rec.Key != key || !filepath.IsAbs(rec.Root) || strings.IndexByte(rec.Root, 0) >= 0 || ProjectKey(rec.Root) != key {
			return nil, fmt.Errorf("invalid project record %q", key)
		}
	}
	return records, nil
}

// ListProjects returns all registered project records sorted by root path.
func (p Paths) ListProjects() ([]ProjectRecord, error) {
	records, err := p.readProjects()
	if err != nil {
		return nil, err
	}
	projects := make([]ProjectRecord, 0, len(records))
	for _, record := range records {
		projects = append(projects, record)
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Root < projects[j].Root })
	return projects, nil
}

// RemoveProject deletes a project record by key. A missing file or key is a no-op.
func (p Paths) RemoveProject(key string) error {
	if _, err := os.Stat(p.ProjectsFile); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	unlock, err := state.LockOperation(p.ConfigDir, "projects")
	if err != nil {
		return err
	}
	defer unlock()
	records, err := p.readProjects()
	if err != nil {
		return err
	}
	if _, ok := records[key]; !ok {
		return nil
	}
	delete(records, key)
	return state.Write(p.ProjectsFile, records)
}
