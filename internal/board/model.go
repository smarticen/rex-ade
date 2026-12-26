package board

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// RepoInfo describes a Git repository (or non-Git workspace directory) shown on the board.
type RepoInfo struct {
	Name        string   `json:"name"`
	Path        string   `json:"path,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	ActiveRoles []string `json:"active_roles,omitempty"`
}

// MemberStatus captures a single member defined in team.md and/or active in the current tab.
type MemberStatus struct {
	taskID, paneToken string // A focus request must still target this precise binding.
	ownerID           string
	Name              string            `json:"name"`
	Alias             string            `json:"alias"`
	Lead              bool              `json:"lead,omitempty"`
	Active            bool              `json:"active"`
	Harness           string            `json:"harness,omitempty"`
	Repo              string            `json:"repo,omitempty"`
	ReviewOnly        bool              `json:"review_only,omitempty"`
	Permission        string            `json:"permission,omitempty"`
	Readonly          bool              `json:"readonly,omitempty"`
	Role              string            `json:"role,omitempty"`
	Phase             string            `json:"phase,omitempty"`
	RexStatus         rex.ProgramStatus `json:"rex_status,omitempty"`
	Pending           int               `json:"pending,omitempty"`
	BlockID           string            `json:"block_id,omitempty"`
	Lifecycle         string            `json:"lifecycle,omitempty"`
}

// WorkflowEdge represents one collaboration route annotated with live tab status.
type WorkflowEdge struct {
	From          string `json:"from"`
	To            string `json:"to"`
	Bidirectional bool   `json:"bidirectional,omitempty"`
	Label         string `json:"label,omitempty"`
	Active        bool   `json:"active"`
	Recent        bool   `json:"recent,omitempty"`
}

// ActivityItem captures a recent collaboration message in the current tab.
type ActivityItem struct {
	From      string    `json:"from"`
	To        string    `json:"to"`
	Body      string    `json:"body"`
	Group     bool      `json:"group,omitempty"`
	Status    string    `json:"status,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Snapshot is a point-in-time view rendered by the workflow board pane.
type Snapshot struct {
	teamFiles        []string       // Candidate paths to watch, including absent overrides.
	taskName         string         // Display-only label. Keep the stored slug in JSON.
	StateError       string         `json:"state_error,omitempty"`
	Offline          bool           `json:"offline,omitempty"`
	ProjectName      string         `json:"project_name"`
	Root             string         `json:"root"`
	SessionID        string         `json:"session_id,omitempty"`
	WindowID         string         `json:"window_id,omitempty"`
	TaskSlug         string         `json:"task_slug,omitempty"`
	TeamSource       string         `json:"team_source"`
	TeamScope        string         `json:"team_scope,omitempty"`
	TeamFile         string         `json:"team_file,omitempty"`
	TeamError        string         `json:"team_error,omitempty"`
	WorkflowInferred bool           `json:"workflow_inferred,omitempty"`
	Repos            []RepoInfo     `json:"repos"`
	Members          []MemberStatus `json:"members"`
	Workflow         []WorkflowEdge `json:"workflow"`
	Recent           []ActivityItem `json:"recent,omitempty"`
	ActiveCount      int            `json:"active_count"`
	TotalCount       int            `json:"total_count"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// CollectOptions configures snapshot gathering.
type CollectOptions struct {
	BlockID   string // the board itself, distinct from an invocation source
	Sync      bool   // Track individual pane closures only while a live board is running.
	Paths     config.Paths
	Registry  *config.HarnessRegistry
	Client    rex.Client
	Root      string
	SessionID string
	WindowID  string
	TeamFile  string
	TaskSlug  string
	Now       func() time.Time
	GitBranch func(dir string) string
}

// Collect reads a detached snapshot. The optional synchronization takes a
// short write lock only if Rex confirmed a change to this particular tab.
func Collect(opts CollectOptions) Snapshot {
	return collect(context.Background(), opts)
}

func collect(ctx context.Context, opts CollectOptions) Snapshot {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	snap := Snapshot{SessionID: opts.SessionID, WindowID: opts.WindowID, UpdatedAt: now()}
	reg := &state.Registry{}
	if opts.Paths.StateDir != "" {
		stored, err := state.Snapshot(opts.Paths.StateDir)
		if err != nil {
			snap.StateError = err.Error()
		} else {
			reg = stored
		}
	}
	task := reg.FindTaskByWindow(opts.SessionID, opts.WindowID)
	root := opts.Root
	if root == "" && task != nil {
		root = task.Root
	}
	if dir, err := config.ResolveProjectRoot(root); err == nil {
		root = dir
	}
	snap.Root, snap.ProjectName = root, filepath.Base(root)
	if snap.ProjectName == "." || snap.ProjectName == string(filepath.Separator) {
		snap.ProjectName = "workspace"
	}

	agents := snap.tabAgents(reg, task)
	agents, status := snap.observe(ctx, opts, task, agents)
	taskID := snap.identify(task, agents, opts.TaskSlug)
	roster := snap.readTeam(opts, task, taskID)
	pending := snap.readActivity(reg, taskID)
	snap.readMembers(task, agents, roster, status, pending)
	snap.readWorkflow(roster)
	snap.Repos = readRepos(ctx, root, snap.ProjectName, opts.GitBranch, snap.Members)
	return snap
}

func (s *Snapshot) identify(task *state.Task, agents []*state.Agent, slug string) string {
	if task != nil {
		s.TaskSlug = task.DisplayName()
		s.taskName = display.TaskTitle(task)
		return task.ID
	}
	// Only infer an identity for a single tab. A project-wide view must not
	// randomly select a session override from an unrelated tab.
	if s.SessionID != "" || s.WindowID != "" {
		// A task hint belongs to the invoking shell. A different, unmanaged
		// tab must not inherit that shell's conversation or team override.
		slug = ""
		if s.WindowID != "" && len(agents) > 0 {
			slug = agents[0].TaskKey()
		}
	}
	s.TaskSlug = slug
	if slug != "" {
		s.taskName = display.TaskName(&state.Task{ID: slug, Root: s.Root})
	} else {
		s.taskName = s.ProjectName
	}
	if s.TaskSlug == "" && s.WindowID != "" {
		s.TaskSlug = config.SanitizeSlug(s.WindowID)
	}
	return slug
}

func (s *Snapshot) readTeam(opts CollectOptions, t *state.Task, id string) *team.Team {
	request := team.ResolveOptions{Paths: opts.Paths, ProjectKey: config.ProjectKey(s.Root), TaskID: id, ExplicitFile: opts.TeamFile}
	if t != nil {
		request.TaskTeamFile = t.TeamFile
		// The launcher supplies a provisional path before committing the
		// layout. Once bound, follow the same team resolution as spawn.
		if opts.BlockID != "" && t.Layout.BoardBlock == opts.BlockID && t.TeamFile == opts.TeamFile {
			request.ExplicitFile = ""
		}
		if t.Project != "" {
			request.ProjectKey = t.Project
		}
	}
	s.TeamSource = "blank"
	resolved, err := team.Resolve(request)
	if request.ExplicitFile != "" {
		s.teamFiles = []string{resolved.Path}
	} else {
		s.teamFiles = []string{resolved.ProjectPath, resolved.SessionPath, request.TaskTeamFile}
		if opts.Paths.TeamsDir != "" && id != "" {
			s.teamFiles = append(s.teamFiles, opts.Paths.TaskTeamFilePath(request.ProjectKey, id))
		}
	}
	if err != nil && (opts.Paths.TeamsDir != "" || opts.TeamFile != "") {
		s.TeamSource, s.TeamError = "error", err.Error()
	}
	s.TeamFile = resolved.Path
	if s.TeamFile != "" {
		roster, err := team.Load(s.TeamFile)
		if err == nil {
			if issues := roster.Validate(opts.Registry); len(issues) > 0 {
				s.TeamSource, s.TeamScope, s.TeamError = "error", string(resolved.Scope), issues[0].String()
				return &team.Team{}
			}
			s.TeamSource, s.TeamScope = "team.md", string(resolved.Scope)
			return roster
		}
		if !os.IsNotExist(err) {
			s.TeamSource, s.TeamScope, s.TeamError = "error", string(resolved.Scope), err.Error()
		}
	}
	return &team.Team{}
}

func readRepos(ctx context.Context, root, name string, branch func(string) string, members []MemberStatus) []RepoInfo {
	repos := config.DiscoverRepos(root)
	if len(repos) == 0 {
		return []RepoInfo{{Name: name}}
	}
	result := make([]RepoInfo, 0, len(repos))
	for _, rel := range repos {
		if ctx.Err() != nil {
			break
		}
		path := filepath.Join(root, rel)
		item := RepoInfo{Path: rel, Name: rel}
		if rel == "." {
			item.Name = name
		}
		if branch != nil {
			item.Branch = branch(path)
		} else {
			item.Branch = detectGitBranch(ctx, path)
		}
		for _, m := range members {
			if m.Active && rel != "." && m.Repo == rel {
				item.ActiveRoles = append(item.ActiveRoles, m.Alias)
			}
		}
		result = append(result, item)
	}
	return result
}

func detectGitBranch(parent context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(parent, 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
