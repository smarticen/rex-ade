package layout

import (
	"cmp"
	"fmt"
	"strings"
	"unicode"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// StartOptions controls optional workflow board pane, task name, explicit team file, and launcher shell behavior for rex-ade start.
type StartOptions struct {
	NoBoard    bool
	BoardRatio int
	KeepShell  bool
	TaskName   string
	TeamFile   string // optional explicit team.md path; empty uses project-level team.md if present, else starts a blank group chat
}

func (scheduler *Scheduler) Start(blockID, root string, members []string) ([]rex.Block, error) {
	return scheduler.StartWithOptions(blockID, root, members, StartOptions{})
}

func (s *Scheduler) StartWithOptions(blockID, root string, members []string, opts StartOptions) ([]rex.Block, error) {
	if blockID == "" {
		return nil, fmt.Errorf("run rex-ade start inside a Rex tab")
	}
	if opts.BoardRatio != 0 && (opts.BoardRatio < 10 || opts.BoardRatio > 45) {
		return nil, fmt.Errorf("board ratio must be between 10 and 45, got %d", opts.BoardRatio)
	}
	rec, err := s.Paths.RegisterProject(root)
	if err != nil {
		return nil, err
	}
	unlock, err := state.LockOperation(s.Paths.StateDir, "layout")
	if err != nil {
		return nil, err
	}
	defer unlock()
	snap, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	anchor, blocks, err := s.availableAnchor(snap, blockID)
	if err != nil {
		return nil, err
	}
	plan := taskPlan{task: &state.Task{SessionID: anchor.SessionID, WindowID: anchor.WindowID, Manual: true}, anchor: anchor, existing: blocks}
	if err := s.planStart(&plan, snap, rec, members, opts, false); err != nil {
		return nil, err
	}
	res, err := s.launch(&plan)
	return res.blocks, err
}

func (s *Scheduler) availableAnchor(snap *state.Registry, id string) (rex.Block, []rex.Block, error) {
	b, err := rex.Inspect(s.Client, id)
	if err != nil {
		return rex.Block{}, nil, err
	}
	if b.ID != id || b.SessionID == "" || b.WindowID == "" {
		return rex.Block{}, nil, fmt.Errorf("cannot identify current Rex tab")
	}
	blocks, err := s.Client.ListBlocks(b.SessionID, b.WindowID)
	if err != nil {
		return rex.Block{}, nil, err
	}
	ids := blockIDs(blocks)
	if len(ids) != len(blocks) || ids[""] {
		return rex.Block{}, nil, fmt.Errorf("inconsistent Rex block list")
	}
	for _, t := range snap.Tasks {
		if t.Status != state.TaskStatusActive || t.WindowID != b.WindowID || t.SessionID != b.SessionID {
			continue
		}
		if t.Layout.BoardBlock == id {
			return rex.Block{}, nil, fmt.Errorf("workflow pane cannot be a launcher")
		}
		for _, p := range t.Panes {
			if !p.Closed && ids[p.BlockID] {
				return rex.Block{}, nil, fmt.Errorf("team already running in this tab")
			}
		}
	}
	for _, block := range blocks {
		if block.SessionID != b.SessionID || block.WindowID != b.WindowID || (block.ID == id && !samePane(b, block)) {
			return rex.Block{}, nil, fmt.Errorf("unexpected pane in current Rex tab")
		}
		if a := snap.Agents[block.ID]; a != nil && !a.Released {
			return rex.Block{}, nil, fmt.Errorf("team already running in this tab")
		}
	}
	if !ids[id] {
		return rex.Block{}, nil, fmt.Errorf("original pane left the tab")
	}
	return b, blocks, nil
}

// CreateTask keeps the project-session command's lead-only layout. All launch
// paths share validation, identity, environment and rollback semantics.
// An empty session selects the project session after the full plan validates.
func (s *Scheduler) CreateTask(rec config.ProjectRecord, sessionID, name string, useWorktree bool) (TaskResult, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return TaskResult{}, fmt.Errorf("task name is required")
	}
	unlock, err := state.LockOperation(s.Paths.StateDir, "layout")
	if err != nil {
		return TaskResult{}, err
	}
	defer unlock()
	snap, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return TaskResult{}, err
	}
	bound := snap.Sessions[rec.Root]
	if sessionID != "" && bound != sessionID {
		return TaskResult{}, fmt.Errorf("unmanaged project session")
	}
	// IDs are permanent and can have a numeric suffix. Distinct names,
	// especially non-Latin ones, can share the same filesystem slug.
	for _, a := range snap.Agents {
		if bound == "" || a == nil || a.Session != bound || a.Released || !a.Lead {
			continue
		}
		current := cmp.Or(snap.Tasks[a.TaskKey()].DisplayName(), a.Task)
		if !strings.EqualFold(current, name) {
			continue
		}
		if b, err := rex.Inspect(s.Client, a.Block); err == nil && a.Matches(b) {
			return TaskResult{}, fmt.Errorf("task already active")
		}
	}
	plan := taskPlan{task: &state.Task{SessionID: sessionID}}
	opts := StartOptions{TaskName: name, NoBoard: true}
	if err := s.planStart(&plan, snap, rec, nil, opts, useWorktree); err != nil {
		return TaskResult{}, err
	}
	if sessionID == "" {
		project, err := s.projectSession(rec)
		if err != nil {
			return TaskResult{}, err
		}
		plan.task.SessionID = project.Session.ID
	}
	res, err := s.launch(&plan)
	if err != nil {
		return TaskResult{}, err
	}
	p := plan.panes[0]
	return TaskResult{
		Window: res.window, LeadBlock: res.blocks[0], LeadCommand: p.command, ContextFile: p.ContextFile,
		TeamFile: plan.team.Path, ProjectTeamFile: plan.team.ProjectPath, TaskTeamFile: plan.team.SessionPath,
		TeamScope: plan.team.Scope, WorkDir: p.WorkDir, ColdStart: !plan.team.Exists,
		TaskID:   plan.task.ID,
		FocusErr: res.focusErr,
	}, nil
}

func (s *Scheduler) planStart(plan *taskPlan, reg *state.Registry, rec config.ProjectRecord, members []string, opts StartOptions, isolated bool) error {
	t := plan.task
	t.Name = strings.TrimSpace(opts.TaskName)
	if strings.IndexFunc(t.Name, unicode.IsControl) >= 0 {
		return fmt.Errorf("invalid task name")
	}
	t.ID = reg.NextTaskID(config.SanitizeSlug(cmp.Or(t.Name, t.WindowID)))
	t.Project, t.Root, t.WorkDir = rec.Key, rec.Root, rec.Root
	resolved, err := team.Resolve(team.ResolveOptions{Paths: s.Paths, ProjectKey: rec.Key, TaskID: t.ID, ExplicitFile: opts.TeamFile, Scope: "project"})
	if err != nil {
		return err
	}
	if resolved.Scope == team.ScopeExplicit {
		resolved.Scope = team.Scope(resolved.EnvScope())
		if resolved.Scope == team.ScopeSession {
			resolved.SessionPath = resolved.Path
			plan.boardTeamFile = resolved.Path
		}
	}
	plan.team = resolved
	t.TeamFile = resolved.SessionPath
	var roster *team.Team
	var lead team.Member
	var layout team.LayoutConfig
	if resolved.Exists || strings.TrimSpace(opts.TeamFile) != "" {
		roster, err = s.loadRoster(resolved)
		if err != nil {
			return err
		}
		lead = roster.Members[roster.Lead]
		layout = roster.Layout
	} else {
		if len(members) > 0 {
			return fmt.Errorf("cannot pre-spawn %s without a team.md (default project team: %s)", strings.Join(members, " "), resolved.ProjectPath)
		}
		lead, err = DefaultLead(s.Registry)
		if err != nil {
			return err
		}
	}
	roles := []string{"@" + lead.Name}
	if len(members) > workerLimit(layout) {
		return fmt.Errorf("select up to %d teammates", workerLimit(layout))
	}
	seen := map[string]bool{team.AliasKey(lead.Name): true}
	for _, requested := range members {
		name := strings.TrimPrefix(requested, "@")
		if _, ok := roster.Members[name]; !ok || seen[team.AliasKey(name)] {
			return fmt.Errorf("unknown or duplicate teammate %q", name)
		}
		seen[team.AliasKey(name)] = true
		roles = append(roles, "@"+name)
	}
	h, ok := s.Registry.Resolve(lead.Harness)
	if !ok || !h.SupportsContext() {
		return fmt.Errorf("lead %s needs a startup context flag", lead.Harness)
	}
	// A task worktree is shared. A lead assigned to a sub-repository may
	// instead have its own checkout, without changing other members' base.
	if isolated || layout.DefaultWorktree || lead.Worktree == "isolated" && (lead.Repo == "" || lead.Repo == ".") {
		if len(rec.Repos) != 1 || rec.Repos[0] != "." {
			return fmt.Errorf("isolation requires a single Git root")
		}
		lead.Worktree = "inherit"
		t.WorkDir, err = ensureGitWorktree(rec.Root, t.ID)
		if err != nil {
			return err
		}
	}
	t.Layout = state.TaskLayout{ShowBoard: !opts.NoBoard && layout.ShowBoard(), BoardRatio: layout.EffectiveBoardRatio(), KeepShell: opts.KeepShell, LeadWorkerRatio: 0.65}
	if opts.BoardRatio > 0 {
		t.Layout.BoardRatio = opts.BoardRatio
	}
	lead.Lifecycle = "teammate"
	dir, err := roleDirectory(rec, t.WorkDir, t.ID, roles[0], lead)
	if err != nil {
		return err
	}
	first := s.planPane(rec, t, resolved, memberPane(lead, roles[0], dir, true))
	var prompt string
	if t.Manual {
		prompt = leadPrompt(rec, roster, roles, resolved, s.Paths.SkillFile)
	} else {
		prompt = BuildLeadContext(rec, lead.Name, resolved.ProjectPath, resolved.SessionPath, s.Paths.SkillFile, resolved.Exists)
	}
	if err := s.prepareFresh(&first, prompt); err != nil {
		return err
	}
	plan.panes = append(plan.panes, first)
	for i, alias := range roles[1:] {
		member := roster.Members[strings.TrimPrefix(alias, "@")]
		member.Lifecycle = "teammate"
		p, err := s.planMember(rec, t, resolved, member, alias, first.Alias, SpawnOptions{WorkDir: t.WorkDir})
		if err != nil {
			return fmt.Errorf("prepare %s: %w", alias, err)
		}
		p.Order = i + 1
		plan.panes = append(plan.panes, p)
	}
	return nil
}

func workerLimit(layout team.LayoutConfig) int {
	if layout.MaxPanes <= 0 {
		return 3
	}
	return layout.MaxPanes
}
