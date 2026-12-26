package layout

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// ResumeOptions controls how a closed (or active) task is resumed.
type ResumeOptions struct {
	TaskQuery      string
	ExpectedStatus string // reject a stale picker action if the task changed state
	CurrentBlock   string // os.Getenv("REX_BLOCK")
	Here           bool   // force in-place restore inside CurrentBlock's tab
	NewTab         bool   // force opening a new tab in the project's Rex session
	Fresh          bool   // restore layout without resuming agent chat sessions
	AllPanes       bool   // also restore panes that were closed individually before tab close
	NoBoard        bool   // override layout to skip opening workflow board pane
	KeepShell      bool   // keep original launcher shell when restoring in-place
	SessionOpts    session.DiscoverOptions
}

// ResumePaneResult reports how each pane was restored.
type ResumePaneResult struct {
	Alias          string   `json:"alias"`
	Harness        string   `json:"harness"`
	BlockID        string   `json:"block_id"`
	AgentSessionID string   `json:"agent_session_id,omitempty"`
	ResumedChat    bool     `json:"resumed_chat"`
	FallbackReason string   `json:"fallback_reason,omitempty"`
	Command        []string `json:"-"`
}

// ResumeResult summarizes the outcome of ResumeTask.
type ResumeResult struct {
	FocusErr      error              `json:"-"`
	Task          *state.Task        `json:"task"`
	AlreadyActive bool               `json:"already_active,omitempty"`
	InPlace       bool               `json:"in_place,omitempty"`
	SessionID     string             `json:"session_id,omitempty"`
	WindowID      string             `json:"window_id,omitempty"`
	BoardBlockID  string             `json:"board_block_id,omitempty"`
	Panes         []ResumePaneResult `json:"panes,omitempty"`
}

// ResumeTask selects an active tab or prepares a complete restore. No Rex
// resource is created until the commands for every requested pane are valid.
func (s *Scheduler) ResumeTask(opts ResumeOptions) (ResumeResult, error) {
	if opts.Here && opts.NewTab {
		return ResumeResult{}, fmt.Errorf("cannot use --here and --new-tab together")
	}
	unlock, err := state.LockOperation(s.Paths.StateDir, "layout")
	if err != nil {
		return ResumeResult{}, err
	}
	defer unlock()
	selected, err := s.refreshSelection(opts.TaskQuery)
	if err != nil {
		return ResumeResult{}, err
	}
	reg, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return ResumeResult{}, err
	}
	before, err := reg.FindTask(state.ExactTask(selected.ID))
	if err != nil {
		return ResumeResult{}, err
	}
	if opts.ExpectedStatus != "" && before.Status != opts.ExpectedStatus {
		return ResumeResult{}, fmt.Errorf("task %q is no longer %s", before.DisplayName(), opts.ExpectedStatus)
	}
	if before.Status == state.TaskStatusActive {
		if err := s.Client.FocusWindow(before.SessionID, before.WindowID); err != nil {
			return ResumeResult{}, fmt.Errorf("focus task %s: %w", before.ID, err)
		}
		return ResumeResult{Task: before, AlreadyActive: true, SessionID: before.SessionID, WindowID: before.WindowID, FocusErr: s.Client.FocusSession(before.SessionID)}, nil
	}
	plan, err := s.planRestore(reg, before, opts)
	if err != nil {
		return ResumeResult{}, err
	}
	created, err := s.launch(&plan)
	if err != nil {
		return ResumeResult{}, err
	}
	t := plan.task
	res := ResumeResult{Task: t, SessionID: t.SessionID, WindowID: t.WindowID, BoardBlockID: created.board.ID, InPlace: plan.anchor.ID != "", FocusErr: created.focusErr}
	for i, p := range plan.panes {
		res.Panes = append(res.Panes, ResumePaneResult{
			Alias: p.Alias, Harness: p.Harness, BlockID: created.blocks[i].ID, AgentSessionID: p.AgentSessionID,
			ResumedChat: p.resumed, FallbackReason: p.fallback, Command: p.command,
		})
	}
	return res, nil
}

func (s *Scheduler) planRestore(reg *state.Registry, before *state.Task, opts ResumeOptions) (taskPlan, error) {
	t := before.Clone()
	plan := taskPlan{task: t, before: before, fresh: opts.Fresh}
	if !before.HasLead() {
		return plan, fmt.Errorf("task %q has no lead pane to restore", before.DisplayName())
	}
	if opts.Here && opts.CurrentBlock == "" {
		return plan, fmt.Errorf("--here requires running inside an active Rex tab")
	}
	if !opts.NewTab && opts.CurrentBlock != "" {
		anchor, blocks, err := s.availableAnchor(reg, opts.CurrentBlock)
		if err != nil && opts.Here {
			return plan, fmt.Errorf("cannot restore in-place: %w", err)
		}
		if err == nil && (opts.Here || len(blocks) == 1) {
			plan.anchor, plan.existing = anchor, blocks
			t.SessionID, t.WindowID, t.Manual = anchor.SessionID, anchor.WindowID, true
		}
	}
	if info, err := os.Lstat(t.Root); err != nil || !info.IsDir() {
		return plan, fmt.Errorf("project directory %q is unavailable", t.Root)
	}
	rec, err := s.Paths.RegisterProject(t.Root)
	if err != nil {
		return plan, err
	}
	t.Project = rec.Key
	resolved, err := team.Resolve(team.ResolveOptions{Paths: s.Paths, ProjectKey: rec.Key, TaskID: t.ID, TaskTeamFile: t.TeamFile})
	if err != nil {
		return plan, err
	}
	plan.team = resolved
	if t.TeamFile != "" && filepath.Clean(t.TeamFile) != filepath.Clean(s.Paths.TaskTeamFilePath(rec.Key, t.ID)) && filepath.Clean(t.TeamFile) != filepath.Clean(resolved.ProjectPath) && resolved.Path == t.TeamFile {
		plan.boardTeamFile = t.TeamFile
	}
	t.Layout = t.Layout.Restored(opts.NoBoard, plan.anchor.ID != "" && opts.KeepShell)
	// Reserve every linked conversation, including individually closed slots.
	// Discovery for an earlier pane must not steal a later pane's explicit ID.
	exclude := map[string]bool{}
	owners := map[string]int{}
	for _, other := range reg.Tasks {
		if other == nil {
			continue
		}
		for _, p := range other.Panes {
			if p.AgentSessionID != "" {
				exclude[p.AgentSessionID] = true
				owners[p.AgentSessionID]++
			}
		}
	}
	panes := t.ResumablePanes(opts.AllPanes)
	scan := s.conversationScan(reg.Tasks, opts.SessionOpts)
	for _, saved := range panes {
		p := s.planPane(rec, t, resolved, saved)
		// Older versions saved a configured lead repo even when they
		// launched the lead in the task's shared workspace.
		if p.Lead && p.Repo != "." && (p.WorkDir == rec.Root || filepath.Dir(p.WorkDir) == filepath.Join(rec.Root, ".worktrees")) {
			p.Repo = ""
		}
		repo, err := roleRepository(rec, p.Repo)
		if err != nil {
			return plan, fmt.Errorf("restore %s: %w", p.Alias, err)
		}
		if err := verifyRoleDirectory(repo, p.WorkDir, p.Alias); err != nil {
			return plan, err
		}
		if saved.AgentSessionID != "" && owners[saved.AgentSessionID] == 1 {
			delete(exclude, saved.AgentSessionID)
		}
		if err := s.prepareRestore(&p, t, opts.Fresh, scan, exclude); err != nil {
			return plan, err
		}
		if saved.AgentSessionID != "" {
			exclude[saved.AgentSessionID] = true
		}
		if p.AgentSessionID != "" {
			exclude[p.AgentSessionID] = true
		}
		plan.panes = append(plan.panes, p)
	}
	if plan.anchor.ID == "" {
		sid, err := s.restoreSession(rec, before.SessionID)
		if err != nil {
			return plan, err
		}
		t.SessionID, t.WindowID = sid, ""
	}
	return plan, nil
}

// Inspection and in-pane commands can link conversations while Rex launches
// the new panes. Recheck ownership under the commit lock after SameLayout has
// established that each old slot still has the same block and token.
func (plan *taskPlan) checkRestoreLinks(reg *state.Registry, current *state.Task) error {
	type slot struct{ block, alias string }
	selected := make(map[slot]string, len(plan.panes))
	claimed := make(map[string]string, len(plan.panes))
	for _, p := range plan.panes {
		selected[slot{p.BlockID, p.Alias}] = p.AgentSessionID
		if p.AgentSessionID != "" {
			if _, taken := claimed[p.AgentSessionID]; taken {
				return fmt.Errorf("duplicate conversation for %s", p.Alias)
			}
			claimed[p.AgentSessionID] = p.Alias
		}
	}
	for _, t := range reg.Tasks {
		for i, p := range t.Panes {
			if sid, ok := selected[slot{p.BlockID, p.Alias}]; t == current && ok {
				if sid == p.AgentSessionID {
					continue
				}
				// A fallback to a new chat cannot discard a just-discovered
				// conversation. Only an explicit --fresh can supersede it.
				if !plan.fresh && p.AgentSessionID != plan.before.Panes[i].AgentSessionID {
					return fmt.Errorf("conversation for %s changed during restore", p.Alias)
				}
			}
			if alias, taken := claimed[p.AgentSessionID]; taken {
				return fmt.Errorf("conversation for %s now belongs to another pane", alias)
			}
		}
	}
	return nil
}

func (s *Scheduler) restoreSession(rec config.ProjectRecord, previous string) (string, error) {
	if previous != "" {
		sessions, err := s.Client.ListSessions()
		if err != nil {
			return "", err
		}
		for _, ses := range sessions {
			if ses.ID == previous {
				return previous, nil
			}
		}
	}
	res, err := s.projectSession(rec)
	return res.Session.ID, err
}

func (s *Scheduler) prepareRestore(p *panePlan, t *state.Task, fresh bool, scan *session.Scan, exclude map[string]bool) error {
	if !fresh {
		sid, ok, reason := scan.ResolveForResume(p.Harness, p.AgentSessionID, p.PaneToken, p.WorkDir, p.StartedAt, exclude)
		if ok && !exclude[sid] {
			p.resumed = true
			p.AgentSessionID = sid
			if err := s.buildCommand(p); err == nil {
				return nil
			} else {
				p.fallback = err.Error()
			}
		} else if ok {
			p.fallback = "session already linked to another pane"
		} else {
			p.fallback = reason
		}
	}
	var prompt string
	if p.ContextFile != "" {
		if raw, err := os.ReadFile(p.ContextFile); err == nil {
			prompt = string(raw)
		}
	}
	if prompt == "" {
		prompt = fmt.Sprintf("You are %s inside rex-ade task %s. Read %s. %s", p.Alias, t.DisplayName(), s.Paths.SkillFile, peerProtocol)
	}
	return s.prepareFresh(p, prompt)
}
